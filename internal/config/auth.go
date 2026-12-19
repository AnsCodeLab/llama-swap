package config

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// AuthHookName is the value of an auth hook's `use` key.
type AuthHookName string

const (
	AuthHookAllow    AuthHookName = "allow"
	AuthHookAPIKeys  AuthHookName = "apiKeys"
	AuthHookAuthFile AuthHookName = "authFile"
)

// AuthHookSettings is one auth hook's settings. The concrete type depends on
// the hook's Use; see authHookSettings.
type AuthHookSettings interface {
	Validate() error
}

// AuthHook is one entry of the auth chain. Settings is nil for hooks that
// take no settings.
type AuthHook struct {
	Use      AuthHookName     `yaml:"use"`
	Settings AuthHookSettings `yaml:"settings,omitempty"`
}

// authHookSettings maps each auth hook to a constructor for its settings.
// A nil constructor means the hook takes no settings. Adding a hook type
// means adding a line here and a matching constructor in internal/auth.
var authHookSettings = map[AuthHookName]func() AuthHookSettings{
	AuthHookAllow:    nil,
	AuthHookAPIKeys:  func() AuthHookSettings { return &AuthAPIKeysSettings{} },
	AuthHookAuthFile: func() AuthHookSettings { return &AuthAuthFileSettings{} },
}

// AuthHookNames lists the known auth hooks, sorted.
func AuthHookNames() []AuthHookName {
	names := make([]AuthHookName, 0, len(authHookSettings))
	for name := range authHookSettings {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// AuthAPIKeysSettings are the settings of the apiKeys hook.
type AuthAPIKeysSettings struct {
	Keys []string `yaml:"keys"`
}

func (s *AuthAPIKeysSettings) Validate() error {
	if len(s.Keys) == 0 {
		return fmt.Errorf("settings.keys: at least one key is required")
	}
	for i, key := range s.Keys {
		if err := ValidateAPIKey(key); err != nil {
			return fmt.Errorf("settings.keys[%d]: %w", i, err)
		}
	}
	return nil
}

// AuthAuthFileSettings are the settings of the authFile hook.
type AuthAuthFileSettings struct {
	// Path is the YAML file of roles and keys. It is read at startup and
	// re-read when it changes, without a config reload.
	Path string `yaml:"path"`
}

func (s *AuthAuthFileSettings) Validate() error {
	if s.Path == "" {
		return fmt.Errorf("settings.path: a path to the auth file is required")
	}
	if !filepath.IsAbs(s.Path) {
		return fmt.Errorf("settings.path: %q must be an absolute path", s.Path)
	}
	return nil
}

// ValidateAPIKey checks one API key. The authFile hook uses it for the plain
// keys in its file, so both hooks accept the same keys from clients.
func ValidateAPIKey(key string) error {
	if key == "" {
		return fmt.Errorf("api key cannot be empty")
	}
	if strings.Contains(key, " ") {
		return fmt.Errorf("api key cannot contain spaces")
	}
	return nil
}

// UnmarshalYAML decodes `use` first, then decodes `settings` into the struct
// registered for that hook. Unknown hooks, keys other than `use` and
// `settings`, and settings keys the hook does not have are errors. It
// follows MonitorConfig.UnmarshalYAML.
func (h *AuthHook) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: an auth hook must be a mapping with a `use` key", node.Line)
	}

	var use AuthHookName
	var settingsNode *yaml.Node
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		switch key.Value {
		case "use":
			if err := value.Decode(&use); err != nil {
				return err
			}
		case "settings":
			settingsNode = value
		default:
			return fmt.Errorf("line %d: unknown auth hook key %q, expected `use` or `settings`", key.Line, key.Value)
		}
	}

	if use == "" {
		return fmt.Errorf("line %d: auth hook is missing `use`", node.Line)
	}
	newSettings, known := authHookSettings[use]
	if !known {
		return fmt.Errorf("line %d: unknown auth hook %q, valid hooks are: %s", node.Line, use, joinAuthHookNames())
	}

	hasSettings := settingsNode != nil && !(settingsNode.Kind == yaml.ScalarNode && settingsNode.Tag == "!!null")
	h.Use = use
	h.Settings = nil
	if newSettings == nil {
		if hasSettings {
			return fmt.Errorf("line %d: auth hook %q takes no settings", settingsNode.Line, use)
		}
		return nil
	}

	settings := newSettings()
	if hasSettings {
		if err := decodeStrict(settingsNode, settings); err != nil {
			return fmt.Errorf("line %d: invalid settings for auth hook %q: %w", settingsNode.Line, use, err)
		}
	}
	h.Settings = settings
	return nil
}

func joinAuthHookNames() string {
	names := AuthHookNames()
	parts := make([]string, len(names))
	for i, name := range names {
		parts[i] = string(name)
	}
	return strings.Join(parts, ", ")
}

// EffectiveAuth returns the auth chain to run. This fork enforces its own
// credential model (apiKeys entries and/or HTTP Basic Auth) in an outer
// middleware, so the inner chain always allows with full access: the route
// table's grant checks then pass through exactly as they do with no auth
// configured upstream.
func (c Config) EffectiveAuth() []AuthHook {
	return []AuthHook{{Use: AuthHookAllow}}
}

// validateAuth checks the fork's credential model: auth.username and
// auth.password must both be set or both empty. A lone one is almost
// certainly a typo and would otherwise silently lock everyone out (password
// set, username empty never matches) or leave the server unprotected.
func validateAuth(c Config) error {
	if (c.Auth.Username == "") != (c.Auth.Password == "") {
		return fmt.Errorf("auth.username and auth.password must both be set, or both empty to disable protection")
	}
	return nil
}
