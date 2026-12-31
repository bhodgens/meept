package setup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const runtimeDownloadTimeout = 10 * time.Minute

var (
	runtimeHookMu         sync.RWMutex
	runtimeStatusProvider func() RuntimeStatus
)

// SetRuntimeStatusProvider wires the optional runtime status hook. The CLI or
// daemon may set it to report richer runtime state; passing nil clears it and
// restores the manifest-path check in RealEnv.RuntimeStatus.
func SetRuntimeStatusProvider(fn func() RuntimeStatus) {
	runtimeHookMu.Lock()
	runtimeStatusProvider = fn
	runtimeHookMu.Unlock()
}

// RuntimeStatus reports the local runtime installation.
func (e *RealEnv) RuntimeStatus() RuntimeStatus {
	runtimeHookMu.RLock()
	provider := runtimeStatusProvider
	runtimeHookMu.RUnlock()
	if provider != nil {
		return provider()
	}
	release := pinnedRuntimeRelease
	home := e.Home()
	candidates := []string{
		filepath.Join(home, "deps", "llama.cpp", release.Version, "bin", "llama-server"),
		filepath.Join(home, "deps", "llama.cpp", "bin", "llama-server"),
	}
	for _, path := range candidates {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return RuntimeStatus{
				Installed: true,
				Version:   release.Version,
				Detail:    "llama-server at " + path,
			}
		}
	}
	return RuntimeStatus{
		Detail: fmt.Sprintf("llama.cpp %s not installed under %s", release.Version, filepath.Join(home, "deps", "llama.cpp")),
	}
}

// InstallRuntime installs the pinned llama.cpp prebuilt release for this
// platform into $MEEPT_HOME/deps/llama.cpp/<version>/. It refuses to download
// when the manifest entry has no SHA-256 pin, refuses a hash mismatch, and
// marks the installed llama-server executable.
func (e *RealEnv) InstallRuntime(ctx context.Context, source ModelSource) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("setup: install runtime: %w", err)
	}
	switch source {
	case ModelSourceLocalLlama:
	case ModelSourceLocalMLX:
		return fmt.Errorf("setup: install runtime: local-mlx is managed by mlx_lm, not the llama.cpp runtime manifest; install mlx-lm manually")
	default:
		return fmt.Errorf("setup: install runtime: no local runtime is required for model source %q", source)
	}
	release := pinnedRuntimeRelease
	platform := currentPlatform()
	asset, ok := release.assetFor(platform)
	if !ok {
		return fmt.Errorf("setup: runtime manifest has no asset for %s; fill internal/setup/runtime_manifest.go", platform)
	}
	if strings.TrimSpace(asset.SHA256) == "" {
		return fmt.Errorf("setup: runtime manifest pin missing sha256 for %s; fill internal/setup/runtime_manifest.go", platform)
	}
	targetDir := filepath.Join(e.Home(), "deps", "llama.cpp", release.Version)
	targetBin := filepath.Join(targetDir, "bin", "llama-server")
	if info, err := os.Stat(targetBin); err == nil && !info.IsDir() {
		return nil
	}
	prefix := filepath.Join(e.Home(), "deps", "llama.cpp")
	if err := os.MkdirAll(prefix, 0o755); err != nil {
		return fmt.Errorf("setup: create runtime prefix %s: %w", prefix, err)
	}
	stage, err := os.MkdirTemp(prefix, ".llama-stage-*")
	if err != nil {
		return fmt.Errorf("setup: create runtime staging dir under %s: %w", prefix, err)
	}
	defer func() {
		if rmErr := os.RemoveAll(stage); rmErr != nil && !os.IsNotExist(rmErr) {
			slog.Warn("setup: clean runtime staging dir", "dir", stage, "error", rmErr)
		}
	}()
	archivePath := filepath.Join(stage, "llama.tar.gz")
	if err := downloadVerified(ctx, asset.URL, asset.SHA256, archivePath); err != nil {
		return err
	}
	extractDir := filepath.Join(stage, "extract")
	if err := os.MkdirAll(extractDir, 0o755); err != nil {
		return fmt.Errorf("setup: create runtime extract dir %s: %w", extractDir, err)
	}
	if err := extractTarGz(archivePath, extractDir); err != nil {
		return err
	}
	binPath, err := findRuntimeServer(extractDir)
	if err != nil {
		return err
	}
	root := filepath.Dir(filepath.Dir(binPath)) // <root>/bin/llama-server
	if err := os.MkdirAll(filepath.Dir(targetDir), 0o755); err != nil {
		return fmt.Errorf("setup: create runtime parent for %s: %w", targetDir, err)
	}
	if err := os.RemoveAll(targetDir); err != nil {
		return fmt.Errorf("setup: replace existing runtime at %s: %w", targetDir, err)
	}
	if err := os.Rename(root, targetDir); err != nil {
		return fmt.Errorf("setup: install runtime to %s: %w", targetDir, err)
	}
	if err := os.Chmod(targetBin, 0o755); err != nil {
		return fmt.Errorf("setup: chmod runtime binary %s: %w", targetBin, err)
	}
	return nil
}

// downloadVerified fetches url into dest and refuses to keep it when the
// SHA-256 does not match wantSHA.
func downloadVerified(ctx context.Context, url, wantSHA, dest string) error {
	dctx, cancel := context.WithTimeout(ctx, runtimeDownloadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(dctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("setup: runtime download request %s: %w", url, err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("setup: runtime download %s: %w", url, err)
	}
	defer func() {
		if cerr := resp.Body.Close(); cerr != nil {
			slog.Warn("setup: close runtime download body", "url", url, "error", cerr)
		}
	}()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("setup: runtime download %s: HTTP %d", url, resp.StatusCode)
	}
	out, err := os.Create(dest)
	if err != nil {
		return fmt.Errorf("setup: create runtime archive %s: %w", dest, err)
	}
	hasher := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, hasher), resp.Body); err != nil {
		if cerr := out.Close(); cerr != nil {
			return fmt.Errorf("setup: download runtime archive %s: %w (close: %v)", dest, err, cerr)
		}
		return fmt.Errorf("setup: download runtime archive %s: %w", dest, err)
	}
	if err := out.Close(); err != nil {
		return fmt.Errorf("setup: close runtime archive %s: %w", dest, err)
	}
	got := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(got, strings.TrimSpace(wantSHA)) {
		return fmt.Errorf("setup: runtime archive sha256 mismatch for %s: got %s, want %s", url, got, wantSHA)
	}
	return nil
}

// extractTarGz unpacks archivePath under destDir, rejecting entries that
// escape destDir.
func extractTarGz(archivePath, destDir string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return fmt.Errorf("setup: open runtime archive %s: %w", archivePath, err)
	}
	defer func() {
		if cerr := f.Close(); cerr != nil {
			slog.Warn("setup: close runtime archive", "path", archivePath, "error", cerr)
		}
	}()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("setup: read runtime archive %s: %w", archivePath, err)
	}
	defer func() {
		if cerr := gz.Close(); cerr != nil {
			slog.Warn("setup: close runtime gzip", "path", archivePath, "error", cerr)
		}
	}()
	tr := tar.NewReader(gz)
	cleanDest, err := filepath.Abs(destDir)
	if err != nil {
		return fmt.Errorf("setup: resolve runtime extract dir %s: %w", destDir, err)
	}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("setup: read runtime archive entry: %w", err)
		}
		cleanName := filepath.Clean(hdr.Name)
		if cleanName == "." || cleanName == "" {
			continue
		}
		if strings.HasPrefix(cleanName, ".."+string(filepath.Separator)) || filepath.IsAbs(cleanName) {
			return fmt.Errorf("setup: runtime archive entry escapes destination: %q", hdr.Name)
		}
		target := filepath.Join(cleanDest, cleanName)
		if !strings.HasPrefix(target, cleanDest+string(filepath.Separator)) && target != cleanDest {
			return fmt.Errorf("setup: runtime archive entry escapes destination: %q", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return fmt.Errorf("setup: create runtime dir %s: %w", target, err)
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return fmt.Errorf("setup: create runtime dir for %s: %w", target, err)
			}
			mode := os.FileMode(hdr.Mode) & 0o777
			if mode == 0 {
				mode = 0o644
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
			if err != nil {
				return fmt.Errorf("setup: create runtime file %s: %w", target, err)
			}
			if _, err := io.Copy(out, tr); err != nil {
				if cerr := out.Close(); cerr != nil {
					return fmt.Errorf("setup: extract runtime file %s: %w (close: %v)", target, err, cerr)
				}
				return fmt.Errorf("setup: extract runtime file %s: %w", target, err)
			}
			if err := out.Close(); err != nil {
				return fmt.Errorf("setup: close runtime file %s: %w", target, err)
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return fmt.Errorf("setup: create runtime dir for %s: %w", target, err)
			}
			if err := os.Symlink(hdr.Linkname, target); err != nil {
				return fmt.Errorf("setup: create runtime symlink %s: %w", target, err)
			}
		}
	}
}

// findRuntimeServer locates <root>/bin/llama-server under dir.
func findRuntimeServer(dir string) (string, error) {
	var found string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if d.Name() == "llama-server" && filepath.Base(filepath.Dir(path)) == "bin" {
			found = path
			return filepath.SkipAll
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("setup: inspect runtime archive: %w", err)
	}
	if found == "" {
		return "", fmt.Errorf("setup: runtime archive has no bin/llama-server under %s", dir)
	}
	return found, nil
}
