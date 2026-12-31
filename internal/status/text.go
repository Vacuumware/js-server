package status

import (
	"bufio"
	"fmt"
	"io"
	"strings"
)

// WriteText writes the page as plain text for `jss status`. It leaves out
// what only the running `up` process knows: server status, up since,
// modules dir, script size, ETag, and the embed tag. Every untrusted string
// in p has already passed the safe-text rule.
func WriteText(w io.Writer, p *Page) error {
	b := bufio.NewWriter(w)
	if len(p.Warnings) > 0 {
		fmt.Fprintf(b, "Warnings (%d)\n", len(p.Warnings))
		for _, wn := range p.Warnings {
			switch wn.Kind {
			case "skipped":
				fmt.Fprintf(b, "  Skipped module file %s: %s\n", wn.File, reasonLine(wn.ReasonText, wn.Reason))
			case "missing":
				fmt.Fprintf(b, "  %s has module %s switched on, but it is missing.\n", wn.Site, wn.Module)
			default:
				fmt.Fprintf(b, "  %s has no origins, so its forms cannot send submissions.\n", wn.Site)
			}
		}
		b.WriteString("\n")
	}

	b.WriteString("Overview\n")
	fmt.Fprintf(b, "  Database:     %s\n", p.Database)
	fmt.Fprintf(b, "  Last reload:  %s\n", timeText(p.LastReload))
	fmt.Fprintf(b, "  Submissions:  %d total\n", p.Total)
	for _, c := range p.Counts {
		fmt.Fprintf(b, "    %s: %d today, %d total\n", c.Site, c.Today, c.Total)
	}

	b.WriteString("\nSites\n")
	if len(p.Sites) == 0 {
		b.WriteString("  none\n")
	}
	for _, s := range p.Sites {
		fmt.Fprintf(b, "  %s\n", s.Name)
		origins := strings.Join(s.Origins, ", ")
		if origins == "" {
			origins = "none (submissions are refused)"
		}
		fmt.Fprintf(b, "    Origins:  %s\n", origins)
		mods := make([]string, len(s.Modules))
		for i, m := range s.Modules {
			mods[i] = m.Name + " " + m.State
		}
		fmt.Fprintf(b, "    Modules:  %s\n", orNone(strings.Join(mods, ", ")))
		fmt.Fprintf(b, "    Script:   %s\n", s.Script)
	}

	b.WriteString("\nModules\n")
	fmt.Fprintf(b, "  Last reload:  %s\n", timeText(p.LastReload))
	fmt.Fprintf(b, "  Load error:   %s\n", orNone(p.LoadError))
	for _, m := range p.Loaded {
		fmt.Fprintf(b, "  Loaded:   %s  %s bytes  sha256 %s\n", m.Name, m.Bytes, m.SHA256)
	}
	for _, m := range p.Missing {
		fmt.Fprintf(b, "  Missing:  %s  enabled for %s\n", m.Name, strings.Join(m.Sites, ", "))
	}
	for _, f := range p.Skipped {
		fmt.Fprintf(b, "  Skipped:  %s  %s\n", f.File, reasonLine(f.ReasonText, f.Reason))
	}

	b.WriteString("\nSubmissions\n")
	if len(p.Submissions) == 0 {
		b.WriteString("  none\n")
	} else {
		fmt.Fprintf(b, "  %d newest of %d across all sites\n", len(p.Submissions), p.Total)
	}
	for _, s := range p.Submissions {
		fmt.Fprintf(b, "  #%d  %s  %s  %s  %s\n", s.ID, timeText(s.Time), s.Site, s.Module, s.Origin)
		for _, f := range s.Fields {
			v := f.Value
			if f.Empty {
				v = "—"
			}
			fmt.Fprintf(b, "    %s: %s\n", f.Key, v)
		}
	}
	return b.Flush()
}

func reasonLine(text, code string) string {
	if text == "" {
		return "(" + code + ")"
	}
	return text + " (" + code + ")"
}

func timeText(t Time) string {
	if t.Text == "" {
		return "never"
	}
	return t.Text
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
