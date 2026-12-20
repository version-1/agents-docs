package tasq

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/pelletier/go-toml/v2"
)

// Preserve CLI-managed tables when deploying the repository's Codex template.
func Preserve(path string, base []byte) ([]byte, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return base, nil
	}
	if err != nil {
		return nil, err
	}
	var current map[string]any
	if err = toml.Unmarshal(data, &current); err != nil {
		// Older deployments copied the raw template without config.local.json.
		placeholder := regexp.MustCompile(`(?m)^\{\{codex\.permissions\.project_edit\.(workspace_roots|filesystem|network\.unix_sockets)\}\}\r?$`)
		current = nil
		if err = toml.Unmarshal(placeholder.ReplaceAll(data, nil), &current); err != nil {
			return nil, err
		}
	}
	keep := map[string]any{}
	for _, key := range []string{"plugins", "marketplaces"} {
		if v, ok := current[key]; ok {
			keep[key] = v
		}
	}
	extra, err := toml.Marshal(keep)
	return append(append(base, '\n'), extra...), err
}

func codex(run command, path string) error {
	// marketplace list omits the configured ref.
	if data, err := os.ReadFile(path); err == nil {
		var cfg struct {
			Marketplaces map[string]struct{ Ref string }
		}
		if err := toml.Unmarshal(data, &cfg); err != nil {
			return err
		}
		if ref := cfg.Marketplaces["tasq"].Ref; ref != "" && ref != "main" {
			return fmt.Errorf("check tasq marketplace ref %q", ref)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := refresh(run, true); err != nil {
		return err
	}
	if _, err := run("add", plugin); err != nil {
		return err
	}
	var result struct {
		Installed []struct {
			PluginID string
			Enabled  bool
		}
	}
	if err := read(run, &result, "list", "--marketplace", "tasq"); err != nil {
		return err
	}
	for _, entry := range result.Installed {
		if entry.PluginID == plugin && entry.Enabled {
			return disableLegacy(path)
		}
	}
	return fmt.Errorf("activation not confirmed")
}

// Codex has no plugin disable subcommand. Never remove a cached plugin.
func disableLegacy(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var cfg map[string]any
	if err = toml.Unmarshal(data, &cfg); err != nil {
		return err
	}
	plugins, _ := cfg["plugins"].(map[string]any)
	old, _ := plugins[legacy].(map[string]any)
	if old["enabled"] != true {
		return nil
	}
	old["enabled"] = false
	updated, err := toml.Marshal(cfg)
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".tasq-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(updated)
	closeErr := temp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(temp.Name(), path)
}
