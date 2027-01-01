package claudecode

import (
	"fmt"
	"sort"
	"strings"

	"github.com/diegoazh/kunshi/internal/agents"
	"github.com/diegoazh/kunshi/internal/backup"
	"github.com/diegoazh/kunshi/internal/fsutil"
)

// NeedsInstruction reports whether the pre-filter instruction file is needed (native_review reads it).
func (r *rules) NeedsInstruction() bool { return r.NativeReview != nil }

// Targets lists the rule-owned files to back up (the native-review target).
func (r *rules) Targets() []backup.Target {
	if r.NativeReview == nil {
		return nil
	}
	return []backup.Target{{Path: r.NativeReview.Target}}
}

// Allowed lists the rule-owned files a restore may write: the target, and the
// template, which review changes and backs up.
func (r *rules) Allowed() []string {
	if r.NativeReview == nil {
		return nil
	}
	return []string{r.NativeReview.Target, r.NativeReview.Template}
}

// Before regenerates the native-review file from the unfiltered instruction file.
func (r *rules) Before(rc agents.RuleCtx) (agents.Outcome, error) {
	if r.NativeReview == nil {
		return agents.Outcome{}, nil
	}
	out, err := r.nativeReview(rc, r.NativeReview)
	if err != nil {
		return out, fmt.Errorf("native_review: %w", err)
	}
	return out, nil
}

// After applies output_style and the MCP plugin-duplicate guard.
func (r *rules) After(rc agents.RuleCtx) (agents.Outcome, error) {
	var out agents.Outcome
	say := func(format string, a ...any) { out.Lines = append(out.Lines, fmt.Sprintf(format, a...)) }
	skipped := func(subject, format string, a ...any) {
		say(format, a...)
		out.Notices = append(out.Notices, agents.Notice{Kind: agents.NoticeLinked, Subject: subject, Text: out.Lines[len(out.Lines)-1]})
	}
	settings, state := settingsPath(rc.Profile), stateJSON(rc.Profile)

	if style := r.OutputStyle; style != "" {
		data, changed, err := PlanOutputStyle(settings, style)
		if err != nil {
			return out, fmt.Errorf("output_style: %w", err)
		}
		switch target, linked := fsutil.LinkTarget(settings); {
		case !changed:
			say("output_style: %s already set", style)
		case linked:
			skipped("settings.json", "output_style: skipped, settings.json is a symlink to %s (this tool never replaces a link with a regular file)", target)
		case rc.Write:
			if err := fsutil.WriteFileAtomic(settings, data, 0o600); err != nil {
				return out, err
			}
			say("output_style: set to %s", style)
		default:
			say("output_style: would set to %s", style)
		}
	}

	if r.DropMCPDuplicatedByPlugin {
		dups, err := FindMCPDuplicates(settings, state, r.plugins)
		if err != nil {
			return out, fmt.Errorf("mcp_guard: %w", err)
		}
		var names []string
		for _, d := range dups {
			names = append(names, d.Server)
		}
		switch target, linked := fsutil.LinkTarget(state); {
		case len(names) == 0:
			say("mcp_guard: no duplicates")
		case linked:
			skipped(".claude.json", "mcp_guard: skipped, .claude.json is a symlink to %s (this tool never replaces a link with a regular file); duplicates left: %s", target, strings.Join(names, ", "))
		case rc.Write:
			if err := RemoveMCPServers(state, names); err != nil {
				return out, fmt.Errorf("mcp_guard: %w", err)
			}
			say("mcp_guard: removed %s (provided by an enabled plugin)", strings.Join(names, ", "))
		default:
			say("mcp_guard: would remove %s (provided by an enabled plugin)", strings.Join(names, ", "))
		}
	}
	return out, nil
}

// Drift reports output style, MCP duplicates and native-review drift.
func (r *rules) Drift(rc agents.RuleCtx) []string {
	var d []string
	settings, state := settingsPath(rc.Profile), stateJSON(rc.Profile)
	if style := r.OutputStyle; style != "" {
		if _, changed, err := PlanOutputStyle(settings, style); err != nil || changed {
			d = append(d, fmt.Sprintf("settings.json: the output style is not %s", style))
		}
	}
	if r.DropMCPDuplicatedByPlugin {
		dups, _ := FindMCPDuplicates(settings, state, r.plugins)
		for _, x := range dups {
			d = append(d, fmt.Sprintf("%s is set up twice: on its own and by the plugin %s", x.Server, x.Plugin))
		}
	}
	if nr := r.NativeReview; nr != nil {
		d = append(d, r.nativeDrift(rc, nr)...)
	}
	return d
}

func sortStrings(s []string) { sort.Strings(s) }
