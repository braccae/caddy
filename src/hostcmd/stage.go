package hostcmd

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// stageConfig returns a copy of the main Caddyfile in which every import that
// resolves to fragment is expanded to its matched files, with candidate in
// place of the fragment. Adapt the returned body with filename =
// mainConfigPath so relative imports still resolve as they do for the real
// config. The caller must run cleanup when done.
func stageConfig(mainConfigPath, fragmentPath string, candidate []byte) (body []byte, cleanup func(), err error) {
	mainData, err := os.ReadFile(mainConfigPath)
	if err != nil {
		return nil, nil, fmt.Errorf("read %s: %w", mainConfigPath, err)
	}
	fragmentAbs, err := filepath.Abs(fragmentPath)
	if err != nil {
		return nil, nil, err
	}

	candidateFile, err := os.CreateTemp("", "caddy-host-candidate-*.caddyfile")
	if err != nil {
		return nil, nil, fmt.Errorf("create candidate fragment: %w", err)
	}
	candidatePath := candidateFile.Name()
	cleanup = func() { os.Remove(candidatePath) }
	if _, err := candidateFile.Write(candidate); err != nil {
		candidateFile.Close()
		cleanup()
		return nil, nil, fmt.Errorf("write candidate fragment: %w", err)
	}
	if err := candidateFile.Close(); err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("write candidate fragment: %w", err)
	}

	mainDir := filepath.Dir(mainConfigPath)
	lines := strings.SplitAfter(string(mainData), "\n")
	var out strings.Builder
	replaced := false
	for _, line := range lines {
		content := strings.TrimSuffix(line, "\n")
		content = strings.TrimSuffix(content, "\r")
		indent := content[:len(content)-len(strings.TrimLeft(content, " \t"))]
		fields := importFields(strings.TrimSpace(content))
		if len(fields) < 2 || fields[0] != "import" {
			out.WriteString(line)
			continue
		}
		pattern := fields[1]
		if strings.ContainsAny(pattern, "{$") {
			// Environment placeholders and import args cannot be resolved
			// without reimplementing Caddy's import expansion.
			out.WriteString(line)
			continue
		}
		resolved := pattern
		if !filepath.IsAbs(resolved) {
			resolved = filepath.Join(mainDir, resolved)
		}
		matches, _ := filepath.Glob(resolved)
		if len(matches) == 0 {
			if _, statErr := os.Stat(resolved); statErr == nil {
				matches = []string{resolved}
			}
		}
		found := false
		for _, match := range matches {
			abs, _ := filepath.Abs(match)
			if abs == fragmentAbs {
				found = true
				break
			}
		}
		if !found {
			// The fragment may not exist yet; still replace it if the import
			// pattern would match it.
			if ok, _ := filepath.Match(resolved, fragmentAbs); ok {
				matches = append(matches, fragmentAbs)
				sort.Strings(matches)
				found = true
			}
		}
		if !found {
			out.WriteString(line)
			continue
		}

		args := fields[2:]
		for _, match := range matches {
			abs, _ := filepath.Abs(match)
			target := match
			if abs == fragmentAbs {
				target = candidatePath
			}
			out.WriteString(indent)
			out.WriteString("import ")
			out.WriteString(target)
			for _, arg := range args {
				out.WriteString(" ")
				out.WriteString(arg)
			}
			out.WriteString("\n")
		}
		replaced = true
	}
	if !replaced {
		cleanup()
		return nil, nil, fmt.Errorf("main config %s does not import %s; cannot validate a candidate", mainConfigPath, fragmentPath)
	}
	return []byte(out.String()), cleanup, nil
}

// importFields splits an import line and drops a trailing comment.
func importFields(s string) []string {
	fields := strings.Fields(s)
	for i, field := range fields {
		if strings.HasPrefix(field, "#") {
			return fields[:i]
		}
	}
	return fields
}
