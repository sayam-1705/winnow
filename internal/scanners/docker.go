package scanners

import (
	"context"
	"fmt"
	"strings"

	"github.com/sayam-1705/winnow/internal/core"
	"github.com/sayam-1705/winnow/internal/explain"
)

// Docker command lines. Exported to the tests so fake output is keyed on
// exactly what the scanner runs.
var (
	dockerPsArgs = []string{"ps", "-a", "-s", "--filter", "status=exited", "--filter", "status=created",
		"--format", "{{.ID}}|{{.Names}}|{{.Image}}|{{.Size}}"}
	dockerImgArgs = []string{"images", "--filter", "dangling=true", "--format", "{{.ID}}|{{.Size}}"}
	dockerVolArgs = []string{"volume", "ls", "--filter", "dangling=true", "--format", "{{.Name}}"}
	dockerDfArgs  = []string{"system", "df", "--format", "{{.Type}}|{{.Reclaimable}}"}
)

type dockerScanner struct{}

func (dockerScanner) Info() core.Info {
	return core.Info{
		ID:          "docker",
		Name:        "Docker",
		Description: "Stopped containers, dangling images, unused volumes and build cache",
	}
}

func firstField(s string) string {
	f := strings.Fields(s)
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

func parseDockerSize(s string) int64 {
	n, err := core.ParseSize(firstField(s))
	if err != nil {
		return core.SizeUnknown
	}
	return n
}

func (dockerScanner) Scan(ctx context.Context, env *core.Env) ([]core.Item, error) {
	if !env.Run.Has("docker") {
		return nil, nil
	}
	var items []core.Item

	out, err := env.Run.Run(ctx, "docker", dockerPsArgs...)
	if err != nil {
		return nil, fmt.Errorf("docker is installed but not usable (is the daemon running and are you in the docker group?): %w", err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Split(line, "|")
		if len(f) < 4 {
			continue
		}
		id, name, image := f[0], f[1], f[2]
		items = append(items, core.Item{
			ID:         itemID("docker", "container:"+id),
			Scanner:    "docker",
			Title:      "Stopped container " + name,
			Size:       parseDockerSize(f[3]),
			Risk:       core.RiskMedium,
			Reversible: false,
			Explain:    explain.Must("docker.container", "name", name, "image", image),
			Detail:     []string{"id " + id, "image " + image},
			Action:     core.Action{Kind: core.ActionCommand, Cmd: []string{"docker", "rm", id}},
		})
	}

	out, err = env.Run.Run(ctx, "docker", dockerImgArgs...)
	if err == nil {
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			f := strings.Split(line, "|")
			if len(f) < 2 || f[0] == "" {
				continue
			}
			items = append(items, core.Item{
				ID:         itemID("docker", "image:"+f[0]),
				Scanner:    "docker",
				Title:      "Dangling image " + f[0],
				Size:       parseDockerSize(f[1]),
				Risk:       core.RiskLow,
				Reversible: false,
				Explain:    explain.Must("docker.image", "id", f[0]),
				Action:     core.Action{Kind: core.ActionCommand, Cmd: []string{"docker", "rmi", f[0]}},
			})
		}
	}

	out, err = env.Run.Run(ctx, "docker", dockerVolArgs...)
	if err == nil {
		for _, name := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			items = append(items, core.Item{
				ID:         itemID("docker", "volume:"+name),
				Scanner:    "docker",
				Title:      "Unused volume " + shortName(name),
				Size:       core.SizeUnknown,
				Risk:       core.RiskHigh,
				Reversible: false,
				Explain:    explain.Must("docker.volume", "name", name),
				Detail:     []string{"volume " + name},
				Action:     core.Action{Kind: core.ActionCommand, Cmd: []string{"docker", "volume", "rm", name}},
			})
		}
	}

	out, err = env.Run.Run(ctx, "docker", dockerDfArgs...)
	if err == nil {
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			f := strings.SplitN(line, "|", 2)
			if len(f) < 2 || strings.TrimSpace(f[0]) != "Build Cache" {
				continue
			}
			if size := parseDockerSize(f[1]); size > 0 {
				items = append(items, core.Item{
					ID:         itemID("docker", "buildcache"),
					Scanner:    "docker",
					Title:      "Docker build cache",
					Size:       size,
					Risk:       core.RiskLow,
					Reversible: true,
					Explain:    explain.Must("docker.buildcache"),
					Action:     core.Action{Kind: core.ActionCommand, Cmd: []string{"docker", "builder", "prune", "-f"}},
				})
			}
		}
	}
	return items, nil
}

func shortName(s string) string {
	if len(s) > 24 {
		return s[:12] + "..." + s[len(s)-8:]
	}
	return s
}
