package setup

import "runtime"

// RuntimeAsset pins one downloadable llama.cpp prebuilt archive for a
// GOOS/GOARCH platform key ("darwin/arm64", "linux/amd64", ...).
type RuntimeAsset struct {
	Platform string `json:"platform"`
	URL      string `json:"url"`
	SHA256   string `json:"sha256"`
}

// RuntimeRelease is one pinned llama.cpp release: its version tag plus the
// per-platform prebuilt archives.
type RuntimeRelease struct {
	Version string         `json:"version"`
	Assets  []RuntimeAsset `json:"assets"`
}

// pinnedRuntimeRelease pins the llama.cpp prebuilt release meept installs.
//
// Version b9660 matches the build floor enforced by
// scripts/install-llama-cpp.sh (Makefile LLAMA_CPP_MIN_BUILD = 9660), and the
// asset URLs follow that script's naming:
//
//	llama-<ref>-bin-macos-arm64.tar.gz
//	llama-<ref>-bin-macos-x64.tar.gz
//	llama-<ref>-bin-ubuntu-x64.tar.gz
//	llama-<ref>-bin-ubuntu-arm64.tar.gz
//
// SHA-256 values are intentionally EMPTY until filled from the upstream
// release. InstallRuntime refuses to download an unverified archive, so an
// empty pin fails with an actionable error instead of trusting the network.
var pinnedRuntimeRelease = RuntimeRelease{
	Version: "b9660",
	Assets: []RuntimeAsset{
		{
			Platform: "darwin/arm64",
			URL:      "https://github.com/ggml-org/llama.cpp/releases/download/b9660/llama-b9660-bin-macos-arm64.tar.gz",
		},
		{
			Platform: "darwin/amd64",
			URL:      "https://github.com/ggml-org/llama.cpp/releases/download/b9660/llama-b9660-bin-macos-x64.tar.gz",
		},
		{
			Platform: "linux/amd64",
			URL:      "https://github.com/ggml-org/llama.cpp/releases/download/b9660/llama-b9660-bin-ubuntu-x64.tar.gz",
		},
		{
			Platform: "linux/arm64",
			URL:      "https://github.com/ggml-org/llama.cpp/releases/download/b9660/llama-b9660-bin-ubuntu-arm64.tar.gz",
		},
	},
}

// currentPlatform returns the GOOS/GOARCH key used by the runtime manifest.
func currentPlatform() string {
	return runtime.GOOS + "/" + runtime.GOARCH
}

// assetFor returns the pinned asset for platform.
func (r RuntimeRelease) assetFor(platform string) (RuntimeAsset, bool) {
	for _, asset := range r.Assets {
		if asset.Platform == platform {
			return asset, true
		}
	}
	return RuntimeAsset{}, false
}
