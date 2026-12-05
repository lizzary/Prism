package search

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"
	"golang.org/x/image/draw"
	"golang.org/x/sync/semaphore"

	"prism/internal/indexing/vector"
	"prism/internal/media"
	"prism/internal/models"
)

const queryImageLimit = 50 << 20
const queryImageLifetime = 30 * time.Minute

type Picture struct {
	Token   string `json:"token"`
	Preview string `json:"preview"`
	Name    string `json:"name"`
}
type queryImage struct {
	preview []byte
	expiry  context.Context
	// A single file can be queried with different models over its lifetime.
	gate    *semaphore.Weighted
	vectors map[string][]byte
	size    int64
}
type queryImages struct {
	sync.Mutex
	entries map[string]*queryImage
}

func (s *Service) UploadPicture(ctx, lifetime context.Context, body io.Reader, name string) (Picture, error) {
	token := "q_" + strings.ToLower(ulid.Make().String())
	root, err := os.OpenRoot(s.session.Path)
	if err != nil {
		return Picture{}, err
	}
	// Keep the rooted handle until expiry so cleanup addresses the same file
	// even if a later session opens a different gallery.
	path := filepath.Join("temp", token)
	file, err := root.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		root.Close()
		return Picture{}, err
	}
	cleanup := func() {
		err := root.Remove(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Warn("Removing expired query image", "error", err)
		}
		root.Close()
	}
	size, copyErr := io.Copy(file, io.LimitReader(body, queryImageLimit+1))
	err = errors.Join(copyErr, file.Close())
	if err != nil {
		cleanup()
		return Picture{}, err
	}
	if size > queryImageLimit {
		cleanup()
		return Picture{}, problem{"invalid", "query image exceeds 50 MiB"}
	}
	entry := &queryImage{size: size, gate: semaphore.NewWeighted(1), vectors: make(map[string][]byte)}
	err = s.scheduler.Unit(ctx, func() error {
		f, err := root.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		img, err := media.DecodeStill(f, size)
		if err != nil {
			return err
		}
		bounds := img.Bounds()
		w, h := bounds.Dx(), bounds.Dy()
		if edge := max(w, h); edge > 400 {
			dst := image.NewRGBA(image.Rect(0, 0, max(1, w*400/edge), max(1, h*400/edge)))
			draw.CatmullRom.Scale(dst, dst.Bounds(), img, bounds, draw.Src, nil)
			img = dst
		}
		var preview bytes.Buffer
		if err := jpeg.Encode(&preview, img, nil); err != nil {
			return err
		}
		entry.preview = preview.Bytes()
		return ctx.Err()
	})
	if err != nil {
		cleanup()
		if errors.Is(err, media.ErrUnreadable) {
			return Picture{}, problem{"unreadable", err.Error()}
		}
		if errors.Is(err, media.ErrUnsupported) {
			return Picture{}, problem{"unsupported", err.Error()}
		}
		return Picture{}, err
	}
	expires, cancel := context.WithTimeout(lifetime, queryImageLifetime)
	entry.expiry = expires
	s.pictures.Lock()
	s.pictures.entries[token] = entry
	s.pictures.Unlock()
	context.AfterFunc(expires, func() {
		defer cancel()
		s.pictures.Lock()
		delete(s.pictures.entries, token)
		s.pictures.Unlock()
		// Windows cannot remove a file while an inference request is reading it.
		_ = entry.gate.Acquire(context.Background(), 1)
		defer entry.gate.Release(1)
		cleanup()
	})
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	if name == "." || name == "/" {
		name = "image"
	}
	return Picture{Token: token, Preview: "/api/search/images/" + token, Name: name}, nil
}

func (s *Service) picture(token string) (*queryImage, error) {
	s.pictures.Lock()
	defer s.pictures.Unlock()
	entry := s.pictures.entries[token]
	if entry == nil || entry.expiry.Err() != nil {
		return nil, problem{"notFound", "query image expired or not found"}
	}
	return entry, nil
}
func (s *Service) Preview(token string) ([]byte, error) {
	entry, err := s.picture(token)
	if err != nil {
		return nil, err
	}
	return entry.preview, nil
}

func (s *Service) pictureVector(ctx context.Context, token, id string, gpu bool) ([]byte, error) {
	entry, err := s.picture(token)
	if err != nil {
		return nil, err
	}
	if err := entry.gate.Acquire(ctx, 1); err != nil {
		return nil, err
	}
	defer entry.gate.Release(1)
	if entry.expiry.Err() != nil {
		return nil, problem{"notFound", "query image expired"}
	}
	if cached := entry.vectors[id]; cached != nil {
		return cached, nil
	}
	var data []byte
	err = s.scheduler.Unit(ctx, func() error {
		root, err := os.OpenRoot(s.session.Path)
		if err != nil {
			return err
		}
		defer root.Close()
		f, err := root.Open(filepath.Join("temp", token))
		if err != nil {
			return err
		}
		defer f.Close()
		img, err := media.DecodeStill(f, entry.size)
		if err != nil {
			return err
		}
		return s.models.WithModel(ctx, id, gpu, func(m *models.Session) error {
			pixels, err := m.Prepare(img)
			if err != nil {
				return err
			}
			out, err := m.Images(ctx, [][]float32{pixels})
			if err != nil {
				return err
			}
			data = vector.Encode(out[0].Vector)
			return nil
		})
	})
	if errors.Is(err, models.ErrConflict) {
		return nil, problem{"imageModelMissing", "selected embedding model unavailable"}
	}
	if err != nil {
		return nil, err
	}
	entry.vectors[id] = data
	return data, nil
}
