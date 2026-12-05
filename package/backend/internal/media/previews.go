package media

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/image/draw"
	"golang.org/x/sync/singleflight"

	"prism/internal/platform"
)

type Service struct {
	previews     string
	dependencies string
	generation   singleflight.Group
	bytesMu      sync.Mutex
	bytes        int64
	sizes        map[string]int64
	// Hashes prepared since startup may belong to an uncommitted upload.
	// The one-time sweep releases this set when it finishes.
	protected map[string]bool
}

// New counts existing regular files in the background. The counter is
// published before the first generated file is added, avoiding double counts.
func New(ctx context.Context, root, dependenceDir string) *Service {
	s := &Service{previews: filepath.Join(root, "cache", "previews"), dependencies: dependenceDir, sizes: make(map[string]int64), protected: make(map[string]bool)}
	s.bytesMu.Lock()
	go func() {
		defer s.bytesMu.Unlock()
		_ = filepath.WalkDir(s.previews, func(path string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err == nil && d.Type().IsRegular() && cacheRel(d.Name()) != "" && filepath.Join(s.previews, cacheRel(d.Name())) == path {
				if info, err := d.Info(); err == nil {
					s.sizes[d.Name()] = info.Size()
					s.bytes += info.Size()
				}
			}
			return nil
		})
	}()
	return s
}
func (s *Service) PreviewBytes() int64 { s.bytesMu.Lock(); defer s.bytesMu.Unlock(); return s.bytes }
func ValidHash(hash string) bool {
	if len(hash) != 64 || hash != strings.ToLower(hash) {
		return false
	}
	_, err := hex.DecodeString(hash)
	return err == nil
}
func ValidQuality(q string) bool {
	return q == "low" || q == "medium" || q == "high" || q == "original" || q == "display"
}

func (s *Service) OpenPreview(hash, quality string) (*os.File, error) {
	if !ValidHash(hash) || !ValidQuality(quality) {
		return nil, fs.ErrInvalid
	}
	root, err := os.OpenRoot(s.previews)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	for _, ext := range []string{".jpg", ".png"} {
		path := filepath.Join(hash[:2], hash+"-"+quality+ext)
		f, err := root.Open(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() {
			f.Close()
			return nil, fs.ErrInvalid
		}
		return f, nil
	}
	return nil, fs.ErrNotExist
}

// GenerateMissing is called with an open, stable original and an acquired
// work slot. Prepare and on-demand generation coalesce on the content hash.
func (s *Service) GenerateMissing(ctx context.Context, f *os.File, hash string) (string, error) {
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	actual, err := ContentHash(f, st.Size())
	if err != nil {
		return "", err
	}
	if actual != hash {
		return "", fmt.Errorf("%w: original was modified outside the gallery", ErrUnreadable)
	}
	m, err := s.prepare(ctx, f, f.Name(), st.Size(), hash)
	return m.Tone, err
}

func (s *Service) writePreviews(ctx context.Context, m Metadata, src image.Image, alpha bool) (string, error) {
	// The native TIFF bytes remain the original. Cache a browser-decodable
	// copy before downscaling so covers and the lightbox retain every pixel.
	if m.Ext == "tiff" {
		if err := s.encode(m.Hash, "display", src, true); err != nil {
			return "", err
		}
	}
	if m.Kind == "video" {
		if err := s.encode(m.Hash, "original", src, false); err != nil {
			return "", err
		}
	}
	for _, q := range []struct {
		name string
		edge int
	}{{"high", 1600}, {"medium", 800}, {"low", 400}} {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		width, height := src.Bounds().Dx(), src.Bounds().Dy()
		edge := max(width, height)
		if edge > q.edge {
			dst := image.NewRGBA(image.Rect(0, 0, max(1, (width*q.edge+edge/2)/edge), max(1, (height*q.edge+edge/2)/edge)))
			// The full tent filter averages all contributing source pixels
			// when shrinking, including at large scale ratios.
			draw.BiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
			src = dst
		}
		if err := s.encode(m.Hash, q.name, src, alpha); err != nil {
			return "", err
		}
	}
	tone := image.NewRGBA(image.Rect(0, 0, 16, 16))
	draw.CatmullRom.Scale(tone, tone.Bounds(), src, src.Bounds(), draw.Src, nil)
	var r, g, b, a int
	for i := 0; i < len(tone.Pix); i += 4 {
		r += int(tone.Pix[i])
		g += int(tone.Pix[i+1])
		b += int(tone.Pix[i+2])
		a += int(tone.Pix[i+3])
	}
	if a == 0 {
		return "#000000", nil
	}
	return fmt.Sprintf("#%02x%02x%02x", r*255/a, g*255/a, b*255/a), nil
}

func (s *Service) encode(hash, quality string, img image.Image, alpha bool) error {
	ext := ".jpg"
	if alpha {
		ext = ".png"
	}
	name := filepath.Join(hash[:2], hash+"-"+quality+ext)
	root, err := os.OpenRoot(s.previews)
	if err != nil {
		return err
	}
	defer root.Close()
	if _, err := root.Lstat(name); err == nil {
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := root.MkdirAll(hash[:2], 0700); err != nil {
		return err
	}
	tmp := name + "." + rand.Text() + ".tmp"
	out, err := root.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	if alpha {
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		err = enc.Encode(out, img)
	} else {
		err = jpeg.Encode(out, img, &jpeg.Options{Quality: 85})
	}
	var size int64
	if err == nil {
		size, err = out.Seek(0, io.SeekCurrent)
	}
	if err = errors.Join(err, out.Close()); err != nil {
		return err
	}
	s.bytesMu.Lock()
	defer s.bytesMu.Unlock()
	if err = platform.RenameWithin(root, tmp, name); err != nil {
		return err
	}
	base := filepath.Base(name)
	s.bytes += size - s.sizes[base]
	s.sizes[base] = size
	return nil
}
