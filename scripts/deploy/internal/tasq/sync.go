package tasq

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	source = "https://github.com/version-1/tasq.git"
	plugin = "tasq-tools@tasq"
	legacy = "skill-tasq-cli@agents-docs"
)

type command func(...string) ([]byte, error)

func cli(name string) command {
	return func(args ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, name, append([]string{"plugin"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
		cmd.WaitDelay = 3 * time.Second
		data, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("plugin %s: %w", strings.Join(args, " "), err)
		}
		return data, nil
	}
}

func Sync(out io.Writer, dry bool) {
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintln(out, "warning: tasq-tools:", err)
		return
	}
	for _, name := range []string{"codex", "claude"} {
		if _, err := exec.LookPath(name); err != nil {
			fmt.Fprintf(out, "%s: skip tasq-tools (CLI unavailable)\n", name)
			continue
		}
		root := os.Getenv(map[string]string{"codex": "CODEX_HOME", "claude": "CLAUDE_CONFIG_DIR"}[name])
		if root == "" {
			root = filepath.Join(home, "."+name)
		}
		for _, skill := range []string{"tasq-cli", "tasq-permission-check", "tasq-issue-planning"} {
			for _, dir := range []string{root, filepath.Join(home, ".agents")} {
				path := filepath.Join(dir, "skills")
				for _, sub := range []string{"", "external"} {
					file := filepath.Join(path, sub, skill, "SKILL.md")
					if _, err := os.Stat(file); err == nil {
						fmt.Fprintf(out, "warning: duplicate skill kept: %s\n", file)
					}
				}
			}
		}
		fmt.Fprintf(out, "%s: register/refresh %s main, install/update and verify %s, then disable %s if enabled\n", name, source, plugin, legacy)
		if dry {
			continue
		}
		run := cli(name)
		if name == "codex" {
			err = codex(run, filepath.Join(root, "config.toml"))
		} else {
			err = claude(run)
		}
		if err != nil {
			fmt.Fprintf(out, "warning: %s %s: %v\n", name, plugin, err)
		}
	}
}

func read(run command, dst any, args ...string) error {
	data, err := run(append(args, "--json")...)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}

type market struct {
	Name, Source, Repo, URL, Ref string
	MarketplaceSource            struct{ Source, Ref string }
}

func refresh(run command, isCodex bool) error {
	var markets []market
	if isCodex {
		var result struct{ Marketplaces []market }
		if err := read(run, &result, "marketplace", "list"); err != nil {
			return err
		}
		markets = result.Marketplaces
	} else if err := read(run, &markets, "marketplace", "list"); err != nil {
		return err
	}
	if markets == nil {
		return fmt.Errorf("invalid marketplace list")
	}
	for _, m := range markets {
		if m.Name != "tasq" {
			continue
		}
		url, ref, action := m.URL, m.Ref, "update"
		if isCodex {
			url, ref, action = m.MarketplaceSource.Source, m.MarketplaceSource.Ref, "upgrade"
		} else if m.Source == "github" && m.Repo == "version-1/tasq" {
			url = source
		}
		if strings.TrimSuffix(url, "#main") != source || (ref != "" && ref != "main") {
			return fmt.Errorf("check existing tasq marketplace source and ref")
		}
		_, err := run("marketplace", action, "tasq")
		return err
	}
	args := []string{"marketplace", "add", source + "#main"}
	if isCodex {
		args = []string{"marketplace", "add", source, "--ref", "main"}
	}
	_, err := run(args...)
	return err
}

func claudeList(run command) (map[string]bool, error) {
	var entries []struct {
		ID, Scope string
		Enabled   bool
	}
	if err := read(run, &entries, "list"); err != nil {
		return nil, err
	}
	if entries == nil {
		return nil, fmt.Errorf("invalid Claude plugin list")
	}
	state := map[string]bool{}
	for _, p := range entries {
		if p.Scope == "user" || p.Scope == "" {
			state[p.ID] = p.Enabled
		}
	}
	return state, nil
}

func claude(run command) error {
	if err := refresh(run, false); err != nil {
		return err
	}
	before, err := claudeList(run)
	if err != nil {
		return err
	}
	action := "install"
	if _, ok := before[plugin]; ok {
		action = "update"
	}
	if _, err = run(action, "--scope", "user", plugin); err != nil {
		return err
	}
	after, err := claudeList(run)
	if err != nil {
		return err
	}
	if enabled, found := after[plugin]; found && !enabled {
		if _, err = run("enable", "--scope", "user", plugin); err != nil {
			return err
		}
		after, err = claudeList(run)
		if err != nil {
			return err
		}
	}
	if !after[plugin] {
		return fmt.Errorf("activation not confirmed")
	}
	if after[legacy] {
		_, err = run("disable", "--scope", "user", legacy)
	}
	return err
}
