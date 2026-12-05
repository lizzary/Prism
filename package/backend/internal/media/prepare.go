package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif"
	"io"
	"os"
	"strings"
	"time"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

var (
	ErrUnsupported = errors.New("unsupported media")
	ErrUnreadable  = errors.New("unreadable media")
)

type Metadata struct {
	Kind, Ext, Hash, Tone string
	Size                  int64
	Width, Height         int
	Duration              *float64
	CreatedAt             time.Time
	Comfy                 *Comfy
}

func (s *Service) Prepare(ctx context.Context, path string, fallback time.Time) (Metadata, error) {
	return s.PrepareFile(ctx, path, fallback, true)
}

// PrepareFile always builds display metadata and previews. Read the optional
// PNG workflow only when a full metadata index is requested.
func (s *Service) PrepareFile(ctx context.Context, path string, fallback time.Time, full bool) (Metadata, error) {
	f, err := os.Open(path)
	if err != nil {
		return Metadata{}, err
	}
	defer f.Close()
	return s.PrepareOpened(ctx, f, fallback, full)
}

// PrepareOpened reads the same file revision the caller opened under the gallery lock.
func (s *Service) PrepareOpened(ctx context.Context, f *os.File, fallback time.Time, full bool) (Metadata, error) {
	stat, err := f.Stat()
	if err != nil {
		return Metadata{}, err
	}
	hash, err := ContentHash(f, stat.Size())
	if err != nil {
		return Metadata{}, err
	}
	s.bytesMu.Lock()
	if s.protected != nil {
		s.protected[hash] = true
	}
	s.bytesMu.Unlock()
	meta, err := s.prepare(ctx, f, f.Name(), stat.Size(), hash)
	if err == nil && full && meta.Ext == "png" {
		meta.Comfy, _, _ = readPNGMetadata(f, stat.Size(), true)
	}
	if meta.CreatedAt.IsZero() {
		meta.CreatedAt = fallback
		if meta.CreatedAt.IsZero() {
			meta.CreatedAt = time.Now()
		}
	}
	meta.CreatedAt = meta.CreatedAt.UTC()
	return meta, err
}

func (s *Service) prepare(ctx context.Context, f *os.File, path string, size int64, hash string) (Metadata, error) {
	value, err, _ := s.generation.Do(hash, func() (any, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		m := Metadata{Hash: hash, Size: size, Kind: "image"}
		section := func() io.Reader { return io.NewSectionReader(f, 0, size) }
		config, format, err := image.DecodeConfig(section())
		var picture image.Image
		alpha := false
		if err == nil {
			picture, alpha, err = decodeStill(f, size, config, format, &m)
			if err != nil {
				return nil, err
			}
		} else {
			var header [512]byte
			n, _ := f.ReadAt(header[:], 0)
			m.Ext = videoFormat(header[:n])
			if m.Ext == "" {
				if !errors.Is(err, image.ErrFormat) {
					return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
				}
				return nil, ErrUnsupported
			}
			m.Kind = "video"
			picture, err = s.video(ctx, path, &m)
			if err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
			}
		}
		m.Tone, err = s.writePreviews(ctx, m, picture, alpha)
		if err != nil {
			return nil, err
		}
		return m, nil
	})
	if err != nil {
		return Metadata{}, err
	}
	return value.(Metadata), nil
}

// DecodeStill uses the same dimension checks, frame selection and EXIF rotation
// for a search picture as for an image entering the library.
func DecodeStill(f *os.File, size int64) (image.Image, error) {
	cfg, format, err := image.DecodeConfig(io.NewSectionReader(f, 0, size))
	if errors.Is(err, image.ErrFormat) {
		return nil, ErrUnsupported
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	pic, _, err := decodeStill(f, size, cfg, format, &Metadata{})
	return pic, err
}
func decodeStill(f *os.File, size int64, config image.Config, format string, m *Metadata) (image.Image, bool, error) {
	var picture image.Image
	var err error
	alpha := false
	if !validDimensions(config.Width, config.Height) {
		return nil, false, fmt.Errorf("%w: invalid image dimensions", ErrUnreadable)
	}
	m.Ext = format
	var meta *io.SectionReader
	switch format {
	case "png":
		var raw []byte
		_, raw, alpha = readPNGMetadata(f, size, false)
		if len(raw) > 0 {
			meta = io.NewSectionReader(bytes.NewReader(raw), 0, int64(len(raw)))
		}
	case "jpeg":
		m.Ext = "jpg"
		meta = jpegEXIF(f, size)
	case "tiff":
		meta = io.NewSectionReader(f, 0, size)
	case "webp":
		var raw []byte
		raw, alpha = webpFlags(f, size)
		if len(raw) > 0 {
			meta = io.NewSectionReader(bytes.NewReader(raw), 0, int64(len(raw)))
		}
	case "bmp":
		var dib [16]byte
		if _, err := f.ReadAt(dib[:], 14); err == nil {
			alpha = binary.LittleEndian.Uint32(dib[:4]) > 40 && binary.LittleEndian.Uint16(dib[14:16]) == 32
		}
	}
	orientation, date := exifInfo(meta)
	m.CreatedAt = date
	picture, _, err = image.Decode(io.NewSectionReader(f, 0, size))
	if err != nil {
		return nil, false, fmt.Errorf("%w: %v", ErrUnreadable, err)
	}
	if !alpha {
		switch pix := picture.(type) {
		case *image.NRGBA, *image.NRGBA64:
			alpha = format == "tiff"
		case *image.RGBA:
			alpha = format == "tiff" && !pix.Opaque()
		case *image.RGBA64:
			alpha = format == "tiff" && !pix.Opaque()
		case *image.Paletted:
			for _, c := range pix.Palette {
				_, _, _, a := c.RGBA()
				if a < 65535 {
					alpha = true
					break
				}
			}
		}
	}
	if format == "gif" && picture.Bounds() != image.Rect(0, 0, config.Width, config.Height) {
		canvas := image.NewRGBA(image.Rect(0, 0, config.Width, config.Height))
		draw.Draw(canvas, picture.Bounds(), picture, picture.Bounds().Min, draw.Src)
		picture = canvas
		alpha = true
	}
	picture = oriented(picture, orientation)
	m.Width, m.Height = picture.Bounds().Dx(), picture.Bounds().Dy()
	return picture, alpha, nil
}

func validDimensions(w, h int) bool {
	return w > 0 && h > 0 && w <= 1<<26 && h <= 1<<26 && int64(w)*int64(h) <= 120_000_000
}

func webpFlags(src io.ReaderAt, size int64) (exif []byte, alpha bool) {
	var h [8]byte
	for off := int64(12); off+8 <= size; {
		if _, err := src.ReadAt(h[:], off); err != nil {
			return
		}
		n := int64(binary.LittleEndian.Uint32(h[4:]))
		if n > size-off-8 {
			return
		}
		switch string(h[:4]) {
		case "ALPH":
			alpha = true
		case "VP8X":
			var flag [1]byte
			if n > 0 {
				_, _ = src.ReadAt(flag[:], off+8)
				alpha = alpha || flag[0]&0x10 != 0
			}
		case "VP8L":
			var flag [5]byte
			if n >= 5 {
				_, _ = src.ReadAt(flag[:], off+8)
				alpha = alpha || flag[4]&0x10 != 0
			}
		case "EXIF":
			if n <= maxMetadata {
				exif = make([]byte, n)
				_, _ = src.ReadAt(exif, off+8)
			}
		}
		off += 8 + n + n%2
	}
	return
}

func oriented(src image.Image, o int) image.Image {
	if o < 2 || o > 8 {
		return src
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	bounds := image.Rect(0, 0, dw, dh)
	var out draw.Image
	switch src.(type) {
	case *image.Gray16, *image.RGBA64, *image.NRGBA64:
		out = image.NewNRGBA64(bounds)
	default:
		out = image.NewNRGBA(bounds)
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var dx, dy int
			switch o {
			case 2:
				dx, dy = w-1-x, y
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dx, dy = x, h-1-y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			out.Set(dx, dy, src.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return out
}

func videoFormat(h []byte) string {
	if len(h) >= 12 {
		switch {
		case string(h[4:8]) == "ftyp":
			end := min(uint64(len(h)), uint64(binary.BigEndian.Uint32(h[:4])))
			if end < 16 {
				return ""
			}
			for off := uint64(8); off+4 <= end; off += 4 {
				if off == 12 {
					continue
				} // minor version, not a brand
				brand := string(h[off : off+4])
				switch brand {
				case "avif", "avis", "heic", "heix", "mif1", "msf1", "hevc", "hevx", "heis", "hevs":
					return ""
				}
				if strings.HasPrefix(brand, "3gp") || strings.HasPrefix(brand, "3g2") {
					return ""
				}
			}
			switch string(h[8:12]) {
			case "qt  ":
				return "mov"
			case "M4V ", "M4VH", "M4VP":
				return "m4v"
			}
			return "mp4"
		case string(h[4:8]) == "moov", string(h[4:8]) == "mdat", string(h[4:8]) == "wide", string(h[4:8]) == "free":
			// Older QuickTime files may start with a movie atom instead of ftyp.
			return "mov"
		case bytes.Equal(h[:4], []byte{0x1a, 0x45, 0xdf, 0xa3}):
			if strings.Contains(string(h), "webm") {
				return "webm"
			}
			return "mkv"
		}
	}
	return ""
}
