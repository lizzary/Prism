// Package gpuinference manages optional ONNX CUDA binaries in the installation.
package gpuinference

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"prism/internal/platform"
)

var ErrGPUUnavailable = errors.New("gpuUnavailable")

const directory = "gpuInference"
const LockName = ".gpu-inference.lock"

type distribution struct {
	version, sha256 string
	bytes           int64
}

// Both archives contain the Windows x64 ORT core and its matching CUDA EP.
// NVIDIA driver, math libraries and cuDNN come from the host.
var distributions = map[int]distribution{
	12: {"1.26.0", "2820b8cca24b7c2817f28aa6ea8774a5c519295caa7447b86d190c7079aabf0f", 187934177},
	13: {"1.27.0", "20da5e7a22409e77bb8f7796920fe0931da16741a61037f0138ec812072e71f8", 206656242},
}

var libraries = []string{"onnxruntime.dll", "onnxruntime_providers_shared.dll", "onnxruntime_providers_cuda.dll"}

type receipt struct {
	DeviceID    string           `json:"deviceId"`
	Name        string           `json:"name,omitempty"`
	CUDA        int              `json:"cuda"`
	ArchiveHash string           `json:"archiveSha256"`
	Sizes       map[string]int64 `json:"sizes"`
}

// Installation describes the accepted runtime: the adapter it was verified on,
// the ONNX Runtime release, the size of its files on disk and of its download.
type Installation struct {
	DeviceID string `json:"deviceId"`
	Name     string `json:"name"`
	CUDA     int    `json:"cuda"`
	Runtime  string `json:"runtime"`
	Bytes    int64  `json:"bytes"`
	Download int64  `json:"download"`
}

// Download is the ONNX Runtime package a CUDA toolkit major needs.
func Download(cuda int) (version string, size int64, ok bool) {
	dist, ok := distributions[cuda]
	return dist.version, dist.bytes, ok
}

func installedReceipt(depDir string) (receipt, error) {
	root, err := os.OpenRoot(depDir)
	if err != nil {
		return receipt{}, err
	}
	defer root.Close()
	data, err := root.ReadFile(filepath.Join(directory, "manifest.json"))
	if err != nil {
		return receipt{}, err
	}
	var r receipt
	if err := json.Unmarshal(data, &r); err != nil {
		return receipt{}, err
	}
	dist, ok := distributions[r.CUDA]
	if !ok || r.DeviceID == "" || r.ArchiveHash != dist.sha256 {
		return receipt{}, ErrGPUUnavailable
	}
	for _, name := range libraries {
		info, err := root.Lstat(filepath.Join(directory, name))
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() != r.Sizes[name] {
			return receipt{}, fmt.Errorf("%w: incomplete installation: %s", ErrGPUUnavailable, name)
		}
	}
	return r, nil
}

func Installed(depDir string) (deviceID string, ok bool) {
	r, err := installedReceipt(depDir)
	return r.DeviceID, err == nil
}

// installed describes the accepted installation, or nil when there is none.
func installed(depDir string) *Installation {
	r, err := installedReceipt(depDir)
	if err != nil {
		return nil
	}
	dist := distributions[r.CUDA]
	in := &Installation{DeviceID: r.DeviceID, Name: r.Name, CUDA: r.CUDA, Runtime: dist.version, Download: dist.bytes}
	for _, size := range r.Sizes {
		in.Bytes += size
	}
	return in
}

// Resolve remaps the persisted UUID to the current CUDA ordinal. Reordering or
// removing adapters must never send inference to a different card.
func Resolve(depDir string) (string, int, error) {
	r, err := installedReceipt(depDir)
	if err != nil {
		return "", 0, fmt.Errorf("%w: %w", ErrGPUUnavailable, err)
	}
	report, err := Probe(context.Background())
	if err != nil {
		return "", 0, fmt.Errorf("%w: %w", ErrGPUUnavailable, err)
	}
	for _, d := range report.Devices {
		if d.ID == r.DeviceID && d.CUDA == r.CUDA {
			return filepath.Join(depDir, directory), d.Ordinal, nil
		}
	}
	return "", 0, fmt.Errorf("%w: selected device or CUDA runtime unavailable", ErrGPUUnavailable)
}

func Remove(depDir string) error {
	root, err := os.OpenRoot(depDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	return errors.Join(root.RemoveAll(directory), root.RemoveAll(directory+".partial"))
}

func Install(ctx context.Context, depDir string, device Device, report func(done, total int64), verify func(context.Context, string, int) error) error {
	dist, ok := distributions[device.CUDA]
	if !ok || device.ID == "" {
		return ErrGPUUnavailable
	}
	const pkg = "microsoft.ml.onnxruntime.gpu.windows"
	url := fmt.Sprintf("https://api.nuget.org/v3-flatcontainer/%s/%s/%s.%s.nupkg", pkg, dist.version, pkg, dist.version)
	ctx, cancel := context.WithTimeout(ctx, 45*time.Minute)
	defer cancel()
	return installArchive(ctx, depDir, device, dist, url, report, verify)
}

func installArchive(ctx context.Context, depDir string, device Device, dist distribution, url string, report func(int64, int64), verify func(context.Context, string, int) error) error {
	if err := os.MkdirAll(depDir, 0755); err != nil {
		return err
	}
	root, err := os.OpenRoot(depDir)
	if err != nil {
		return err
	}
	defer root.Close()
	const stage = directory + ".partial"
	if err := root.Mkdir(stage, 0755); err != nil {
		return err
	}
	defer root.RemoveAll(stage)
	archive := filepath.Join(stage, "package.nupkg")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("fetch GPU runtime: HTTP %d", res.StatusCode)
	}
	if res.ContentLength >= 0 && res.ContentLength != dist.bytes {
		return errors.New("GPU archive size mismatch")
	}
	f, err := root.OpenFile(archive, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	hash := sha256.New()
	progress := downloadProgress{total: dist.bytes, report: report}
	n, err := io.Copy(io.MultiWriter(f, hash, &progress), io.LimitReader(res.Body, dist.bytes+1))
	if err != nil {
		return err
	}
	if n != dist.bytes || hex.EncodeToString(hash.Sum(nil)) != dist.sha256 {
		return errors.New("GPU archive checksum mismatch")
	}
	z, err := zip.NewReader(f, n)
	if err != nil {
		return err
	}
	r := receipt{DeviceID: device.ID, Name: device.Name, CUDA: device.CUDA, ArchiveHash: dist.sha256, Sizes: map[string]int64{}}
	for _, name := range append([]string{"LICENSE", "ThirdPartyNotices.txt"}, libraries...) {
		if err := ctx.Err(); err != nil {
			return err
		}
		entry := name
		if filepath.Ext(name) == ".dll" {
			entry = "runtimes/win-x64/native/" + name
		}
		size, err := extract(root, filepath.Join(stage, name), z, entry)
		if err != nil {
			return err
		}
		r.Sizes[name] = size
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := root.Remove(archive); err != nil {
		return err
	}
	if err := verify(ctx, filepath.Join(depDir, stage), device.Ordinal); err != nil {
		return err
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := root.WriteFile(filepath.Join(stage, "manifest.json"), data, 0644); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return platform.RenameWithin(root, stage, directory)
}

func extract(root *os.Root, target string, z *zip.Reader, entry string) (int64, error) {
	src, err := z.Open(entry)
	if err != nil {
		return 0, err
	}
	defer src.Close()
	out, err := root.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, src)
	return n, errors.Join(err, out.Close())
}

type downloadProgress struct {
	done, total int64
	last        time.Time
	report      func(int64, int64)
}

func (p *downloadProgress) Write(b []byte) (int, error) {
	p.done += int64(len(b))
	if p.report != nil && (p.done == p.total || time.Since(p.last) >= 200*time.Millisecond) {
		p.report(p.done, p.total)
		p.last = time.Now()
	}
	return len(b), nil
}
