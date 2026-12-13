package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/sayam-1705/winnow/internal/core"
)

// scannerIDs validates scanner ids. A short name such as "npm" or "deb" is
// accepted for "pkg-npm" or "app-deb". With a prefix (the packages and apps
// commands) the short name always means that kind of list, so "apt" is
// "pkg-apt" and not the APT cleanup scanner; without one an exact id wins.
func scannerIDs(eng *core.Engine, ids []string, prefix string) ([]string, error) {
	known := map[string]bool{}
	var list []string
	for _, s := range eng.Scanners {
		known[s.Info().ID] = true
		list = append(list, s.Info().ID)
	}
	var out []string
	for _, id := range ids {
		switch {
		case prefix != "" && known[prefix+id]:
			out = append(out, prefix+id)
		case known[id]:
			out = append(out, id)
		case known["pkg-"+id]:
			out = append(out, "pkg-"+id)
		case known["app-"+id]:
			out = append(out, "app-"+id)
		default:
			return nil, fmt.Errorf("unknown scanner %q (available: %s)", id, strings.Join(list, ", "))
		}
	}
	return out, nil
}

func (a *App) cmdPackages(ctx context.Context, args []string) int {
	return a.cmdInventory(ctx, "packages", "pkg-", "packages", args)
}

func (a *App) cmdApps(ctx context.Context, args []string) int {
	return a.cmdInventory(ctx, "apps", "app-", "applications", args)
}

// cmdInventory lists an inventory of installed things (packages or
// applications) so they can be picked for removal.
func (a *App) cmdInventory(ctx context.Context, cmd, prefix, noun string, args []string) int {
	var asJSON bool
	var filter string
	_, o, eng, code := a.setup(cmd, args, func(fs *flag.FlagSet) {
		fs.BoolVar(&asJSON, "json", false, "print machine-readable JSON")
		fs.StringVar(&filter, "filter", "", "only show packages whose name contains this text")
	})
	if code >= 0 {
		return code
	}
	only, err := scannerIDs(eng, splitList(o.only), prefix)
	if err != nil {
		fmt.Fprintln(a.Err, "winnow:", err)
		return ExitUsage
	}
	if len(only) == 0 {
		for _, s := range eng.Scanners {
			if s.Info().Inventory && strings.HasPrefix(s.Info().ID, prefix) {
				only = append(only, s.Info().ID)
			}
		}
	}
	results, err := eng.Scan(ctx, only, false)
	if err != nil && len(results) == 0 {
		fmt.Fprintln(a.Err, "winnow:", err)
		return ExitFailure
	}
	if filter != "" {
		needle := strings.ToLower(filter)
		for i := range results {
			var kept []core.Item
			for _, it := range results[i].Items {
				if strings.Contains(strings.ToLower(it.Title), needle) {
					kept = append(kept, it)
				}
			}
			results[i].Items = kept
		}
	}
	if asJSON {
		enc := json.NewEncoder(a.Out)
		enc.SetIndent("", "  ")
		if err := enc.Encode(toViews(results)); err != nil {
			fmt.Fprintln(a.Err, "winnow:", err)
			return ExitFailure
		}
		return ExitOK
	}

	total := 0
	for _, r := range results {
		fmt.Fprintf(a.Out, "\n== %s (%s)", r.Scanner.Name, r.Scanner.ID)
		if len(r.Items) > 0 {
			fmt.Fprintf(a.Out, " - %d %s", len(r.Items), noun)
		}
		fmt.Fprintln(a.Out)
		if r.Error != "" {
			fmt.Fprintf(a.Out, "  ! %s\n", r.Error)
		}
		if len(r.Items) == 0 && r.Error == "" {
			fmt.Fprintln(a.Out, "  none found (or the tool is not installed)")
			continue
		}
		tw := tabwriter.NewWriter(a.Out, 0, 4, 2, ' ', 0)
		for _, it := range r.Items {
			status := "removable"
			if it.ReportOnly() {
				status = "keep"
				if it.Scanner == "pkg-apt" || it.Scanner == "app-deb" || it.Scanner == "app-snap" {
					status = "protected"
				}
			}
			info := ""
			if len(it.Detail) > 0 {
				info = it.Detail[0]
			}
			fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\t%s\n", it.ID, core.FormatSize(it.Size), status, it.Title, info)
			total++
		}
		tw.Flush()
	}
	fmt.Fprintf(a.Out, "\n%d %s listed.\n", total, noun)
	fmt.Fprintln(a.Out, "Remove some:  winnow clean --select <id>[,<id>...] --dry-run   (drop --dry-run to do it)")
	fmt.Fprintf(a.Out, "Remove all of one list:  winnow clean --all-in %s --dry-run\n", map[string]string{"pkg-": "pkg-npm", "app-": "app-flatpak"}[prefix])
	fmt.Fprintln(a.Out, "More about one: winnow explain <id>")
	return ExitOK
}
