package media

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"math"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"prism/internal/platform"
)

func (s *Service) command(ctx context.Context, name string, args ...string) *exec.Cmd {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	cmd := exec.CommandContext(ctx, filepath.Join(s.dependencies, name), args...)
	platform.HideWindow(cmd)
	return cmd
}

func limitedOutput(cmd *exec.Cmd, limit int64) ([]byte, error) {
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(pipe, limit+1))
	pipe.Close()
	if int64(len(b)) > limit {
		_ = cmd.Process.Kill()
		err = errors.New("media tool exceeded its output limit")
	}
	return b, errors.Join(err, cmd.Wait())
}

func (s *Service) video(ctx context.Context, path string, m *Metadata) (image.Image, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	format := "mov"
	switch m.Ext {
	case "mkv", "webm":
		format = "matroska"
	}
	args := []string{"-v", "error", "-protocol_whitelist", "file,pipe", "-f", format}
	probe := append([]string(nil), args...)
	probe = append(probe, "-select_streams", "V:0", "-show_format", "-show_streams", "-of", "json", path)
	output, err := limitedOutput(s.command(ctx, "ffprobe", probe...), maxMetadata)
	if err != nil {
		return nil, err
	}
	type tags struct {
		Creation string `json:"creation_time"`
		Rotate   string `json:"rotate"`
	}
	var result struct {
		Streams []struct {
			Index    int    `json:"index"`
			Width    int    `json:"width"`
			Height   int    `json:"height"`
			Duration string `json:"duration"`
			Tags     tags   `json:"tags"`
			Side     []struct {
				Rotation int `json:"rotation"`
			} `json:"side_data_list"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
			Tags     tags   `json:"tags"`
		} `json:"format"`
	}
	if err = json.Unmarshal(output, &result); err != nil {
		return nil, err
	}
	if len(result.Streams) != 1 {
		return nil, errors.New("missing video stream")
	}
	video := result.Streams[0]
	if !validDimensions(video.Width, video.Height) {
		return nil, errors.New("invalid video dimensions")
	}
	duration, err := strconv.ParseFloat(result.Format.Duration, 64)
	if err != nil {
		duration, err = strconv.ParseFloat(video.Duration, 64)
	}
	if err != nil || !isDuration(duration) {
		duration, err = s.packetDuration(ctx, args, path)
		if err != nil {
			return nil, err
		}
	}
	m.Duration = &duration
	m.Width, m.Height = video.Width, video.Height
	rotation, _ := strconv.Atoi(video.Tags.Rotate)
	for _, side := range video.Side {
		if side.Rotation != 0 {
			rotation = side.Rotation
		}
	}
	if rotation%180 == 90 || rotation%180 == -90 {
		m.Width, m.Height = m.Height, m.Width
	}
	for _, t := range []string{result.Format.Tags.Creation, video.Tags.Creation} {
		if date, err := time.Parse(time.RFC3339Nano, t); err == nil {
			m.CreatedAt = date
			break
		}
	}
	frameAt := func(seconds float64) ([]byte, error) {
		frameArgs := append(args, "-nostdin", "-ss", strconv.FormatFloat(seconds, 'f', 6, 64), "-i", path, "-map", fmt.Sprintf("0:%d", video.Index), "-frames:v", "1", "-an", "-f", "image2pipe", "-c:v", "mjpeg", "-q:v", "2", "pipe:1")
		return limitedOutput(s.command(ctx, "ffmpeg", frameArgs...), int64(m.Width)*int64(m.Height)*4+(1<<20))
	}
	at := min(0.6, duration/3)
	poster, err := frameAt(at)
	// A single frame can span the full duration. Seeking past its timestamp
	// leaves no frame to encode, even though the clip plays normally.
	if len(poster) == 0 && at > 0 && ctx.Err() == nil {
		poster, err = frameAt(0)
	}
	if err != nil {
		return nil, err
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(poster))
	if err != nil {
		return nil, err
	}
	if !validDimensions(config.Width, config.Height) {
		return nil, errors.New("invalid poster dimensions")
	}
	return jpeg.Decode(bytes.NewReader(poster))
}

func isDuration(d float64) bool { return !math.IsInf(d, 0) && !math.IsNaN(d) && d >= 0 }

// Browser-recorded WebM often omits the duration. Read packet timestamps
// without decoding frames or holding the packet list in memory.
func (s *Service) packetDuration(ctx context.Context, input []string, path string) (float64, error) {
	args := append([]string(nil), input...)
	args = append(args, "-select_streams", "V:0", "-show_entries", "packet=pts_time,duration_time", "-of", "csv=p=0", path)
	cmd := s.command(ctx, "ffprobe", args...)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return 0, err
	}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	first, last := math.Inf(1), math.Inf(-1)
	scanner := bufio.NewScanner(pipe)
	for scanner.Scan() {
		fields := strings.Split(scanner.Text(), ",")
		pts, err := strconv.ParseFloat(fields[0], 64)
		if err != nil {
			continue
		}
		end := pts
		if len(fields) > 1 {
			if span, err := strconv.ParseFloat(fields[1], 64); err == nil && isDuration(span) {
				end += span
			}
		}
		first = min(first, pts)
		last = max(last, end)
	}
	pipe.Close()
	if err := errors.Join(scanner.Err(), cmd.Wait()); err != nil {
		return 0, err
	}
	if !isDuration(last - first) {
		return 0, errors.New("invalid video duration")
	}
	return last - first, nil
}
