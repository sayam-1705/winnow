package scanners

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/sayam-1705/winnow/internal/core"
	"github.com/sayam-1705/winnow/internal/explain"
)

type devCacheDef struct {
	rel       string
	name      string
	why       string
	ifRemoved string
	risk      core.Risk
}

const rebuilds = "The next build or install is slower because everything is downloaded or compiled again once."

var devCaches = []devCacheDef{
	{".npm/_cacache", "npm cache", "npm saves every package tarball it downloads so repeated installs work offline and fast.", rebuilds, core.RiskLow},
	{".cache/yarn", "Yarn cache", "Yarn keeps downloaded packages here to speed up installs.", rebuilds, core.RiskLow},
	{".cache/pnpm", "pnpm metadata cache", "pnpm caches package metadata to avoid network requests.", rebuilds, core.RiskLow},
	{".local/share/pnpm/store", "pnpm content store", "pnpm stores one copy of every package version and hard-links it into projects.", "Projects keep working (their files are hard links) but the next install downloads packages again.", core.RiskLow},
	{".cache/pip", "pip cache", "pip caches downloaded wheels and source archives.", rebuilds, core.RiskLow},
	{".cargo/registry/cache", "Cargo downloaded crates", "Cargo keeps the .crate archives it downloaded from crates.io.", rebuilds, core.RiskLow},
	{".cargo/registry/src", "Cargo extracted crate sources", "Cargo unpacks crate archives here for building.", rebuilds, core.RiskLow},
	{".cache/go-build", "Go build cache", "The Go toolchain caches compiled packages and test results.", "The next go build or go test recompiles from scratch once.", core.RiskLow},
	{"go/pkg/mod", "Go module cache", "Go stores downloaded module sources here (read-only on purpose).", "Modules are downloaded again the next time a project needs them.", core.RiskLow},
	{".gradle/caches", "Gradle caches", "Gradle caches dependencies, build outputs and wrapper distributions.", rebuilds, core.RiskLow},
	{".m2/repository", "Maven local repository", "Maven stores every dependency it downloads, plus anything you mvn install locally.", "Dependencies are downloaded again. Artifacts you installed locally from your own projects are lost until you rebuild them.", core.RiskMedium},
	{".cache/ms-playwright", "Playwright browsers", "Playwright downloads its own copies of Chromium, Firefox and WebKit.", "Run 'npx playwright install' to download the browsers again (hundreds of MB).", core.RiskLow},
	{".cache/puppeteer", "Puppeteer browsers", "Puppeteer downloads a Chrome build for automation.", "Puppeteer downloads Chrome again on next install or run.", core.RiskLow},
	{".cache/pre-commit", "pre-commit environments", "pre-commit creates virtualenvs and clones hook repositories here.", "Hook environments are recreated the next time you commit.", core.RiskLow},
	{".cache/huggingface", "Hugging Face model cache", "Downloaded models and datasets from the Hugging Face hub.", "Models are downloaded again when a script needs them, which can be many gigabytes.", core.RiskMedium},
	{".cache/torch", "PyTorch cache", "Pretrained weights downloaded by torch.hub and torchvision.", "Weights are downloaded again when a script needs them.", core.RiskMedium},
}

// devCacheNames returns the folder names directly under ~/.cache that the
// developer-cache scanner owns, so the generic cache scanner skips them.
func devCacheNames() map[string]bool {
	m := map[string]bool{}
	for _, d := range devCaches {
		if rest, ok := strings.CutPrefix(d.rel, ".cache/"); ok && !strings.Contains(rest, "/") {
			m[rest] = true
		}
	}
	return m
}

type devCacheScanner struct{}

func (devCacheScanner) Info() core.Info {
	return core.Info{
		ID:          "devcache",
		Name:        "Developer caches",
		Description: "npm, pip, cargo, Go, Gradle, Maven and other tool caches",
	}
}

func (devCacheScanner) Scan(ctx context.Context, env *core.Env) ([]core.Item, error) {
	var items []core.Item
	for _, d := range devCaches {
		p := filepath.Join(env.Home, filepath.FromSlash(d.rel))
		fi, err := os.Lstat(p)
		if err != nil || !fi.IsDir() || env.Excluded(p) {
			continue
		}
		size, err := core.DirSize(ctx, p)
		if ctx.Err() != nil {
			return items, ctx.Err()
		}
		if err != nil || size < minCacheSize {
			continue
		}
		items = append(items, core.Item{
			ID:         itemID("devcache", d.rel),
			Scanner:    "devcache",
			Title:      d.name,
			Path:       p,
			Size:       size,
			Risk:       d.risk,
			Reversible: true,
			Explain:    explain.Must("dev.cache", "name", d.name, "why", d.why, "if_removed", d.ifRemoved),
			Action:     core.Action{Kind: core.ActionDeletePath, Path: p, Permanent: true},
		})
	}
	return capItems(items, env.Cfg.MaxItems), nil
}
