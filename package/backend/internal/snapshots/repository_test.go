package snapshots

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

func acceptanceVideo(t *testing.T, dir string) string {
	t.Helper()
	if supplied := os.Getenv("PRISM_TEST_VIDEO"); supplied != "" {
		return supplied
	}
	if ffmpeg := os.Getenv("PRISM_TEST_FFMPEG"); ffmpeg != "" {
		path := filepath.Join(dir, "test.mov")
		// 129 frames at two bytes per pixel produce 4.03 GiB of raw video.
		cmd := exec.CommandContext(t.Context(), ffmpeg, "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "color=c=slateblue:s=4096x4096:r=24", "-frames:v", "129", "-c:v", "rawvideo", "-pix_fmt", "uyvy422", "-threads", "1", path)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("generate video: %v: %s", err, out)
		}
		return path
	}
	// YUV4MPEG2 can also be generated without a codec or external tools.
	// Each FRAME header is followed by full-sized planar Y, U and V data.
	path := filepath.Join(dir, "test.y4m")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err = io.WriteString(f, "YUV4MPEG2 W4096 H4096 F24:1 Ip A1:1 C420jpeg\n"); err != nil {
		t.Fatal(err)
	}
	var end int64
	for i := range 171 {
		if _, err = io.WriteString(f, "FRAME\n"); err != nil {
			t.Fatal(err)
		}
		stripe := bytes.Repeat([]byte{byte(i)}, 4096)
		if _, err = f.Write(stripe); err != nil {
			t.Fatal(err)
		}
		end, err = f.Seek(4096*4096*3/2-int64(len(stripe)), io.SeekCurrent)
		if err != nil {
			t.Fatal(err)
		}
	}
	if err = f.Truncate(end); err != nil {
		t.Fatal(err)
	}
	return path
}
func TestStreamFourGiB(t *testing.T) {
	if os.Getenv("PRISM_TEST_4GIB") != "1" {
		t.Skip("set PRISM_TEST_4GIB=1 for the streaming memory acceptance test")
	}
	dir := t.TempDir()
	path := acceptanceVideo(t, dir)
	if ffprobe := os.Getenv("PRISM_TEST_FFPROBE"); ffprobe != "" {
		cmd := exec.CommandContext(t.Context(), ffprobe, "-v", "error", "-select_streams", "v:0", "-count_frames", "-show_entries", "stream=codec_name,width,height,nb_read_frames", "-of", "compact=p=0:nk=0", path)
		out, err := cmd.CombinedOutput()
		if err != nil || !bytes.Contains(out, []byte("nb_read_frames=")) {
			t.Fatalf("probe video: %v: %s", err, out)
		}
		t.Logf("ffprobe: %s", bytes.TrimSpace(out))
	}
	src, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		t.Fatal(err)
	}
	size := info.Size()
	if size < 4<<30 {
		t.Fatalf("expected at least 4 GiB; got %d bytes", size)
	}
	repoPath := filepath.Join(dir, "history")
	repo, err := openRepo(repoPath, true)
	if err != nil {
		t.Fatal(err)
	}
	var start runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&start)
	var peak atomic.Uint64
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				if m.HeapAlloc > peak.Load() {
					peak.Store(m.HeapAlloc)
				}
			}
		}
	}()
	defer close(done)
	hash, err := writeBlob(context.Background(), repoPath, src, size)
	if err != nil {
		t.Fatal(err)
	}
	r, n, err := readBlob(repo, hash)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if n != size {
		t.Fatal(n)
	}
	if n, err = io.Copy(io.Discard, r); err != nil || n != size {
		t.Fatal(n, err)
	}
	t.Logf("%d-byte video blob %s, baseline heap %d, peak sampled Go heap %d", size, hash, start.HeapAlloc, peak.Load())
	if peak.Load() > start.HeapAlloc+(64<<20) {
		t.Fatal("streaming heap grew by more than 64 MiB")
	}
}
