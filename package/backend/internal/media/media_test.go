package media

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/image/bmp"
	"golang.org/x/image/tiff"

	"prism/internal/store"
)

func testService(t *testing.T, deps string) (*Service, string) {
	t.Helper()
	dir := t.TempDir()
	for _, path := range []string{"cache/previews", "library/groups"} {
		if err := os.MkdirAll(filepath.Join(dir, path), 0700); err != nil {
			t.Fatal(err)
		}
	}
	return New(t.Context(), dir, deps), dir
}

func put(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSampleHashAndStorageNames(t *testing.T) {
	data := make([]byte, (1<<20)+298773)
	for i := range data {
		data[i] = byte(i % 119)
	}
	for _, size := range []int{0, 17, 1 << 20, len(data)} {
		hash := sha256.New()
		if err := binary.Write(hash, binary.BigEndian, uint64(size)); err != nil {
			t.Fatal(err)
		}
		if size <= 1<<20 {
			hash.Write(data[:size])
		} else {
			for i := 0; i < 16; i++ {
				start := i * (size - 65536) / 15
				hash.Write(data[start : start+65536])
			}
		}
		got, err := ContentHash(bytes.NewReader(data), int64(size))
		if err != nil || got != hex.EncodeToString(hash.Sum(nil)) {
			t.Fatalf("size %d: %s %v", size, got, err)
		}
	}
	for name, want := range map[string]string{"CON.txt": "CON_(2).jpg", "A<>.PNG. ": "A＜＞(2).jpg", "x/y\\z.jpg": "x／y＼z(2).jpg", "COM².extra.jpg": "COM²_.extra(2).jpg"} {
		if got := StoredName(name, "JPG", 2); got != want {
			t.Errorf("%q -> %q, want %q", name, got, want)
		}
	}
	if n := len([]rune(StoredName(strings.Repeat("日", 200)+".jpg", "jpg", 12))); n > 180 {
		t.Fatal(n)
	}
}

func TestFormatsAndPreviews(t *testing.T) {
	s, dir := testService(t, "")
	src := image.NewNRGBA(image.Rect(0, 0, 900, 90))
	for i := 0; i < len(src.Pix); i += 4 {
		copy(src.Pix[i:], []byte{20, 180, 200, 128})
	}
	for _, format := range []struct {
		name   string
		encode func(io.Writer) error
	}{
		{"png", func(w io.Writer) error { return png.Encode(w, src) }},
		{"gif", func(w io.Writer) error { return gif.Encode(w, src, nil) }},
		{"jpg", func(w io.Writer) error { return jpeg.Encode(w, src, nil) }},
		{"tiff", func(w io.Writer) error { return tiff.Encode(w, src, nil) }},
		{"bmp", func(w io.Writer) error { return bmp.Encode(w, src) }},
	} {
		t.Run(format.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := format.encode(&buf); err != nil {
				t.Fatal(err)
			}
			fallback := time.Unix(8888, 0)
			m, err := s.Prepare(t.Context(), put(t, dir, "upload.tmp", buf.Bytes()), fallback)
			if err != nil {
				t.Fatal(err)
			}
			if m.Width != 900 || m.Height != 90 || m.Ext != format.name || m.Size != int64(buf.Len()) || !m.CreatedAt.Equal(fallback) {
				t.Fatalf("wrong metadata %+v", m)
			}
			for q, width := range map[string]int{"high": 900, "medium": 800, "low": 400} {
				f, err := s.OpenPreview(m.Hash, q)
				if err != nil {
					t.Fatal(err)
				}
				cfg, format, err := image.DecodeConfig(f)
				f.Close()
				if err != nil || cfg.Width != width || cfg.Height != width/10 {
					t.Fatalf("%s: %+v %s %v", q, cfg, format, err)
				}
				if m.Ext == "png" && (format != "png" || m.Tone != "#14b3c7" && m.Tone != "#13b3c7" && m.Tone != "#14b4c8") {
					t.Fatalf("alpha preview %s %s", format, m.Tone)
				}
			}
		})
	}
	// A single red pixel in a lossless WebP container.
	data, err := hex.DecodeString("524946461c000000574542505650384c0f0000002f000000000710fd8ffe0722a2ff0100")
	if err != nil {
		t.Fatal(err)
	}
	if m, err := s.Prepare(t.Context(), put(t, dir, "wrong.png", data), time.Time{}); err != nil || m.Ext != "webp" {
		t.Fatalf("webp: %+v %v", m, err)
	}
	if m, err := s.Prepare(t.Context(), put(t, dir, "bad.jpg", []byte("invalid bytes")), time.Time{}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("unsupported: %+v %v", m, err)
	}
	if s.PreviewBytes() <= 0 {
		t.Fatal("cache size is empty")
	}
}

func withChunk(pngData []byte, kind string, body []byte) []byte {
	var chunk bytes.Buffer
	binary.Write(&chunk, binary.BigEndian, uint32(len(body)))
	chunk.WriteString(kind)
	chunk.Write(body)
	binary.Write(&chunk, binary.BigEndian, crc32.ChecksumIEEE(chunk.Bytes()[4:]))
	offset := len(pngData) - 12
	return bytes.Join([][]byte{pngData[:offset], chunk.Bytes(), pngData[offset:]}, nil)
}

func TestComfyPNGChunks(t *testing.T) {
	const prompt = `{"1":{"class_type":"KSampler","inputs":{"seed":1}},"2":{"class_type":"CLIPTextEncode","inputs":{"text":"mountain"}},"3":{"class_type":"CLIPTextEncode","inputs":{"text":"blur"}},"4":{"class_type":"CheckpointLoaderSimple","inputs":{"ckpt_name":"model.safetensors"}},"5":{"class_type":"LoraLoader","inputs":{"model":["4",0]}},"10":{"class_type":"KSamplerAdvanced","inputs":{"positive":["2",0],"negative":["3",0],"model":["5",0],"noise_seed":18446744073709551614,"steps":24,"cfg":7.5,"sampler_name":"euler","scheduler":"normal","denoise":0.9}}}`
	var compressed, pngFile bytes.Buffer
	z := zlib.NewWriter(&compressed)
	z.Write([]byte(prompt))
	z.Close()
	if err := png.Encode(&pngFile, image.NewNRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	s, dir := testService(t, "")
	for _, test := range []struct {
		kind string
		body []byte
	}{
		{"tEXt", []byte("prompt\x00" + prompt)},
		{"zTXt", append([]byte("prompt\x00\x00"), compressed.Bytes()...)},
		{"iTXt", append([]byte("prompt\x00\x01\x00en\x00\x00"), compressed.Bytes()...)},
		{"iTXt", []byte("prompt\x00\x00\x00\x00\x00" + prompt)},
	} {
		m, err := s.Prepare(t.Context(), put(t, dir, "comfy", withChunk(pngFile.Bytes(), test.kind, test.body)), time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		c := m.Comfy
		if c == nil || c.Model != "model.safetensors" || c.Positive != "mountain" || c.Negative != "blur" || c.Seed != "18446744073709551614" || c.Steps == nil || *c.Steps != 24 || c.CFG == nil || *c.CFG != 7.5 || c.Denoise == nil || *c.Denoise != 0.9 {
			t.Fatalf("%s: %+v", test.kind, c)
		}
	}
}

func TestExifOrientationAndCreation(t *testing.T) {
	// A JPEG APP1 segment containing a little-endian TIFF IFD with orientation
	// 6 (rotate clockwise) and DateTime. Offsets below are relative to TIFF.
	var raw bytes.Buffer
	raw.WriteString("Exif\x00\x00II")
	le := binary.LittleEndian
	binary.Write(&raw, le, uint16(42))
	binary.Write(&raw, le, uint32(8))
	binary.Write(&raw, le, uint16(2))
	binary.Write(&raw, le, []uint16{0x112, 3})
	binary.Write(&raw, le, uint32(1))
	binary.Write(&raw, le, uint32(6))
	binary.Write(&raw, le, []uint16{0x132, 2})
	binary.Write(&raw, le, uint32(20))
	binary.Write(&raw, le, uint32(38))
	binary.Write(&raw, le, uint32(0))
	raw.WriteString("2023:06:04 13:00:07\x00")
	var original bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 8, 4))
	img.Set(0, 0, color.White)
	if err := jpeg.Encode(&original, img, nil); err != nil {
		t.Fatal(err)
	}
	var file bytes.Buffer
	file.Write([]byte{0xff, 0xd8, 0xff, 0xe1})
	binary.Write(&file, binary.BigEndian, uint16(raw.Len()+2))
	file.Write(raw.Bytes())
	file.Write(original.Bytes()[2:])
	s, dir := testService(t, "")
	m, err := s.Prepare(t.Context(), put(t, dir, "image", file.Bytes()), time.Time{})
	if err != nil || m.Width != 4 || m.Height != 8 || m.CreatedAt.Local().Year() != 2023 {
		t.Fatalf("%+v %v", m, err)
	}
}

func TestRecoverCommittedAndAbortedPlacement(t *testing.T) {
	_, dir := testService(t, "")
	ctx := t.Context()
	db, _, err := store.Open(ctx, filepath.Join(dir, "prism.db"), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(context.Background())
	newer := []byte("new data")
	source := put(t, dir, "source", newer)
	digest, _ := ContentHash(bytes.NewReader(newer), int64(len(newer)))
	err = db.Write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec("INSERT INTO groups(id,name,created_at,position) VALUES('grp','sample','now',0)"); err != nil {
			return err
		}
		_, err := tx.Exec("INSERT INTO files(id,group_id,stored_name,name,ext,kind,width,height,size,content_hash,created_at,imported_at,search_name) VALUES('file','grp','image.png','image','png','image',1,1,?,?, 'now','now','image.png')", len(newer), digest)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"image.png", "orphan.png"} {
		if err := Stage(ctx, dir, "grp", name, source); err != nil {
			t.Fatal(err)
		}
	}
	target := filepath.Join(dir, "library", "groups", "grp", "files")
	put(t, target, "image.png", []byte("old data"))
	user := put(t, target, "ordinary.txt", []byte("keep"))
	if err := Recover(ctx, dir, db); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(target, "image.png")); !bytes.Equal(data, newer) {
		t.Fatal("committed media not placed")
	}
	if _, err := os.Stat(filepath.Join(target, "orphan.png"+PartialSuffix)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("orphan remains", err)
	}
	// Simulate an aborted overwrite with the same byte count.
	if err := Stage(ctx, dir, "grp", "image.png", put(t, dir, "next", []byte("bad data"))); err != nil {
		t.Fatal(err)
	}
	if err := Recover(ctx, dir, db); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(target, "image.png")); !bytes.Equal(data, newer) {
		t.Fatal("uncommitted overwrite replaced original")
	}
	if data, _ := os.ReadFile(user); string(data) != "keep" {
		t.Fatal("unrelated file changed")
	}
}

func TestOverwriteWhileOriginalIsStreaming(t *testing.T) {
	_, dir := testService(t, "")
	place := func(value string) {
		path := put(t, dir, "incoming", []byte(value))
		if err := Stage(t.Context(), dir, "grp", "photo.png", path); err != nil {
			t.Fatal(err)
		}
		if err := Finish(dir, "grp", "photo.png"); err != nil {
			t.Fatal(err)
		}
	}
	place("old bytes")
	old, err := OpenOriginal(dir, "grp", "photo.png")
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	place("new bytes")
	current, err := OpenOriginal(dir, "grp", "photo.png")
	if err != nil {
		t.Fatal(err)
	}
	defer current.Close()
	for f, want := range map[*os.File]string{old: "old bytes", current: "new bytes"} {
		data, err := io.ReadAll(f)
		if err != nil || string(data) != want {
			t.Fatalf("read %q, want %q: %v", data, want, err)
		}
	}
}

func TestVideoPoster(t *testing.T) {
	dep := os.Getenv("PRISM_TEST_DEPENDENCE")
	if dep == "" {
		t.Skip("set PRISM_TEST_DEPENDENCE to an installation with ffmpeg and ffprobe")
	}
	s, _ := testService(t, dep)
	file := filepath.Join("..", "..", "testdata", "media", "video.webm")
	m, err := s.Prepare(t.Context(), file, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if m.Ext != "webm" || m.Kind != "video" || m.Duration == nil || *m.Duration <= 0 || m.Width == 0 || m.Height == 0 {
		t.Fatalf("%+v", m)
	}
	poster, err := s.OpenPreview(m.Hash, "original")
	if err != nil {
		t.Fatal(err)
	}
	defer poster.Close()
	cfg, _, err := image.DecodeConfig(poster)
	if err != nil || cfg.Width != m.Width || cfg.Height != m.Height {
		t.Fatalf("poster %+v vs %+v, %v", cfg, m, err)
	}
}

func TestVideoContainersAndRotation(t *testing.T) {
	deps := os.Getenv("PRISM_TEST_DEPENDENCE")
	if deps == "" {
		t.Skip("set PRISM_TEST_DEPENDENCE to an installation with ffmpeg and ffprobe")
	}
	s, dir := testService(t, deps)
	for _, container := range []struct{ ext, format, brand string }{{"mov", "mov", "qt  "}, {"mkv", "matroska", ""}, {"mp4", "mp4", "isom"}, {"m4v", "mp4", "M4V "}} {
		t.Run(container.ext, func(t *testing.T) {
			source := filepath.Join(dir, container.ext+".tmp")
			rate := "4"
			if container.ext == "mp4" {
				rate = "1" // The only frame starts before the preferred poster timestamp.
			}
			args := []string{"-v", "error", "-nostdin", "-f", "lavfi", "-i", "color=c=blue:s=64x32:r=" + rate, "-t", "1", "-c:v", "mpeg4", "-metadata", "creation_time=2023-02-01T04:00:00Z", "-f", container.format}
			if container.brand != "" {
				args = append(args, "-brand", container.brand)
			}
			if out, err := s.command(t.Context(), "ffmpeg", append(args, source)...).CombinedOutput(); err != nil {
				t.Fatalf("fixture: %v %s", err, out)
			}
			wantW, wantH := 64, 32
			if container.ext == "mp4" {
				rotated := filepath.Join(dir, "rotated.tmp")
				if out, err := s.command(t.Context(), "ffmpeg", "-v", "error", "-nostdin", "-display_rotation:v:0", "90", "-i", source, "-c", "copy", "-metadata", "creation_time=2023-02-01T04:00:00Z", "-f", "mp4", rotated).CombinedOutput(); err != nil {
					t.Fatalf("rotation: %v %s", err, out)
				}
				source = rotated
				wantW, wantH = 32, 64
			}
			m, err := s.Prepare(t.Context(), source, time.Time{})
			if err != nil || m.Ext != container.ext || m.Width != wantW || m.Height != wantH || m.Duration == nil || *m.Duration <= 0 || m.CreatedAt.Year() != 2023 {
				t.Fatalf("unexpected probe: %+v %v", m, err)
			}
		})
	}
}

func TestUnsupportedContainerBrands(t *testing.T) {
	for _, magic := range []string{"RIFF0000AVI ", "\x00\x00\x00\x14ftypisom0000heic", "\x00\x00\x00\x10ftypavif0000", "\x00\x00\x00\x10ftyp3gp50000"} {
		if got := videoFormat([]byte(magic)); got != "" {
			t.Fatalf("unsupported magic %q recognized as %s", magic, got)
		}
	}
}

func TestConcurrentPreviewRegenerationAndAccounting(t *testing.T) {
	s, dir := testService(t, "")
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewGray(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	file := put(t, dir, "source", data.Bytes())
	m, err := s.Prepare(t.Context(), file, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	before := s.PreviewBytes()
	f, err := s.OpenPreview(m.Hash, "low")
	if err != nil {
		t.Fatal(err)
	}
	path := f.Name()
	f.Close()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	src, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := s.GenerateMissing(t.Context(), src, m.Hash); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if after := s.PreviewBytes(); after != before {
		t.Fatalf("preview bytes after regeneration: %d, initially %d", after, before)
	}
	f, err = s.OpenPreview(m.Hash, "low")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, _, err := image.Decode(f); err != nil {
		t.Fatal(err)
	}
}

func TestOpeningSweepPreservesInFlightUpload(t *testing.T) {
	s, dir := testService(t, "")
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	source := put(t, dir, "source", data.Bytes())
	m, err := s.Prepare(t.Context(), source, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	// Prepare has generated the previews, but CommitFile has not inserted
	// the row used to build the opening reference set yet.
	if err := s.Prune(t.Context(), map[string]bool{}); err != nil {
		t.Fatal(err)
	}
	if !s.HasPreviews(m.Hash, "image") {
		t.Fatal("pruned an in-flight upload")
	}
	reopened := New(t.Context(), dir, "")
	if err := reopened.Prune(t.Context(), map[string]bool{}); err != nil {
		t.Fatal(err)
	}
	if reopened.HasPreviews(m.Hash, "image") || reopened.PreviewBytes() != 0 {
		t.Fatal("unreferenced previews remained on reopen")
	}
}
