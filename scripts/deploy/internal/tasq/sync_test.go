package tasq

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

type step struct{ args, reply string }

func script(t *testing.T, steps ...step) command {
	t.Helper()
	t.Cleanup(func() {
		if len(steps) > 0 {
			t.Errorf("missing calls: %v", steps)
		}
	})
	return func(args ...string) ([]byte, error) {
		got := strings.Join(args, " ")
		if len(steps) == 0 || got != steps[0].args {
			t.Fatalf("unexpected %s, remaining %v", got, steps)
		}
		reply := steps[0].reply
		steps = steps[1:]
		if reply == "offline" {
			return nil, errors.New(reply)
		}
		return []byte(reply), nil
	}
}

func TestCodex(t *testing.T) {
	first := step{"marketplace list --json", `{"marketplaces":[]}`}
	existing := step{"marketplace list --json", `{"marketplaces":[{"name":"tasq","marketplaceSource":{"source":"https://github.com/version-1/tasq.git"}}]}`}
	add := step{"add " + plugin, ""}
	verify := step{"list --marketplace tasq --json", `{"installed":[{"pluginId":"tasq-tools@tasq","enabled":true}]}`}
	for _, tc := range []struct {
		name   string
		failed bool
		steps  []step
	}{
		{"first", false, []step{first, {"marketplace add " + source + " --ref main", ""}, add, verify}},
		{"update", false, []step{existing, {"marketplace upgrade tasq", ""}, add, verify}},
		{"offline", true, []step{existing, {"marketplace upgrade tasq", "offline"}}},
		{"disabled", true, []step{existing, {"marketplace upgrade tasq", ""}, add, {"list --marketplace tasq --json", `{"installed":[{"pluginId":"tasq-tools@tasq","enabled":false}]}`}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			write(t, path, "[plugins.'"+legacy+"']\nenabled=true\n[plugins.other]\nenabled=true\n")
			data, err := Preserve(path, []byte("model='test'"))
			if err != nil {
				t.Fatal(err)
			}
			write(t, path, string(data))
			err = codex(script(t, tc.steps...), path)
			if (err != nil) != tc.failed {
				t.Fatalf("error %v", err)
			}
			data, err = os.ReadFile(path)
			var cfg struct {
				Model   string
				Plugins map[string]struct{ Enabled bool }
			}
			if err != nil || toml.Unmarshal(data, &cfg) != nil || cfg.Model != "test" || !cfg.Plugins["other"].Enabled || cfg.Plugins[legacy].Enabled != tc.failed {
				t.Fatalf("unexpected config %s", data)
			}
		})
	}
}

func TestClaude(t *testing.T) {
	first := step{"marketplace list --json", "[]"}
	existing := step{"marketplace list --json", `[{"name":"tasq","source":"git","url":"https://github.com/version-1/tasq.git","ref":"main"}]`}
	refresh := step{"marketplace update tasq", ""}
	enabled := step{"list --json", `[{"id":"tasq-tools@tasq","enabled":true,"scope":"user"},{"id":"skill-tasq-cli@agents-docs","enabled":true}]`}
	disabled := step{"list --json", `[{"id":"tasq-tools@tasq","enabled":false},{"id":"skill-tasq-cli@agents-docs","enabled":true}]`}
	disable := step{"disable --scope user " + legacy, ""}
	update := step{"update --scope user " + plugin, ""}
	enable := step{"enable --scope user " + plugin, ""}
	if err := claude(script(t, first, step{"marketplace add " + source + "#main", ""}, step{"list --json", "[]"}, step{"install --scope user " + plugin, ""}, enabled, disable)); err != nil {
		t.Fatal(err)
	}
	if err := claude(script(t, existing, refresh, disabled, update, disabled, enable, enabled, disable)); err != nil {
		t.Fatal(err)
	}
	if err := claude(script(t, existing, refresh, enabled, step{"update --scope user " + plugin, "offline"})); err == nil {
		t.Fatal("expected update error")
	}
	if err := claude(script(t, existing, refresh, disabled, update, disabled, enable, disabled)); err == nil {
		t.Fatal("expected activation error")
	}
	if err := claude(script(t, step{"marketplace list --json", `[{"name":"tasq","url":"other"}]`})); err == nil {
		t.Fatal("accepted unrelated source")
	}
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0700); err != nil {
		t.Fatal(err)
	}
}

func TestAvailability(t *testing.T) {
	for _, names := range []string{"", "codex", "claude", "codex claude"} {
		t.Run(names, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("PATH", root)
			t.Setenv("HOME", root)
			t.Setenv("CODEX_HOME", "")
			t.Setenv("CLAUDE_CONFIG_DIR", "")
			for _, name := range strings.Fields(names) {
				write(t, filepath.Join(root, name), "#!/bin/sh\necho "+name+" >> \"$HOME/log\"\nexit 1\n")
			}
			manual := filepath.Join(root, ".agents/skills/tasq-cli/SKILL.md")
			write(t, manual, "keep")
			var out strings.Builder
			Sync(&out, true)
			if _, err := os.Stat(filepath.Join(root, "log")); !os.IsNotExist(err) {
				t.Fatal("dry-run invoked CLI")
			}
			if names != "" && (!strings.Contains(out.String(), manual) || !strings.Contains(out.String(), plugin)) {
				t.Fatal(out.String())
			}
			out.Reset()
			Sync(&out, false)
			log, _ := os.ReadFile(filepath.Join(root, "log"))
			if strings.Join(strings.Fields(string(log)), " ") != names || strings.Count(out.String(), "warning: ") != 2*len(strings.Fields(names)) {
				t.Fatal(string(log), out.String())
			}
			if data, _ := os.ReadFile(manual); string(data) != "keep" {
				t.Fatal("manual skill changed")
			}
		})
	}
}

func TestPreserveLegacyTemplate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	raw, err := os.ReadFile("../../../../codex/config.toml")
	if err != nil {
		t.Fatal(err)
	}
	write(t, path, string(raw)+"\n[plugins.'"+legacy+"']\nenabled=true\n")
	data, err := Preserve(path, []byte("model='test'"))
	if err != nil || !strings.Contains(string(data), legacy) || strings.Contains(string(data), "{{") {
		t.Fatalf("%s: %v", data, err)
	}
	write(t, path, "[invalid")
	if _, err := Preserve(path, nil); err == nil {
		t.Fatal("ignored malformed TOML")
	}
}
