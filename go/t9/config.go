package t9

import (
	"encoding/json"
	"fmt"
	"os"
)

// Config mirrors /etc/gf3-t9.json (the round-15 file, unchanged). JSON key -> field:
//   timeout_ms->TimeoutMS hold_ms->HoldMS start_mode->StartMode modes->Modes letters->Letters one->One
//   zero->Zero star->Star roles->Roles input->Input status_tty->StatusTTY raw_log->RawLog ("_comment" ignored)
type Config struct {
	TimeoutMS int               `json:"timeout_ms"`
	HoldMS    int               `json:"hold_ms"`
	StartMode string            `json:"start_mode"`
	Modes     []string          `json:"modes"`
	Letters   map[string]string `json:"letters"`
	One       string            `json:"one"`
	Zero      string            `json:"zero"`
	Star      string            `json:"star"`
	Roles     map[string]string `json:"roles"`
	Input     string            `json:"input"`
	StatusTTY string            `json:"status_tty"`
	RawLog    string            `json:"raw_log"`
}

func DefaultConfig() *Config {
	return &Config{
		TimeoutMS: 800, HoldMS: 600, StartMode: "Abc", Modes: []string{"Abc", "abc", "ABC", "123"},
		Letters: map[string]string{"2": "abc", "3": "def", "4": "ghi", "5": "jkl", "6": "mno", "7": "pqrs", "8": "tuv", "9": "wxyz"},
		One:     ".,?!-'1", Zero: " ", Star: ".,@/:-_?!*#+=&()'\"",
		Roles: map[string]string{"OK": "ENTER", "SEND": "TAB", "MENU": "ESC", "UP": "UP", "DOWN": "DOWN", "LEFT": "LEFT",
			"RIGHT": "RIGHT", "30": "F1", "48": "CTRL-C", "CAMERA": "CAMERA"},
		Input:     "/dev/input/by-path/platform-78b6000.i2c-event",
		StatusTTY: "/dev/tty1",
		RawLog:    "/run/gf3-t9/raw.log",
	}
}

// LoadConfig = defaults, then each top-level key present in the file REPLACES the default value
// (same semantics as Python's dict.update; maps are replaced, not merged). JSON null -> "".
func LoadConfig(path string) (*Config, error) {
	cfg := DefaultConfig()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return nil, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	set := func(key string, dst interface{}) error {
		if v, ok := raw[key]; ok && string(v) != "null" {
			return json.Unmarshal(v, dst)
		}
		if v, ok := raw[key]; ok && string(v) == "null" {
			if s, isStr := dst.(*string); isStr {
				*s = ""
			}
		}
		return nil
	}
	var letters, roles map[string]string
	for _, f := range []struct {
		k string
		d interface{}
	}{{"timeout_ms", &cfg.TimeoutMS}, {"hold_ms", &cfg.HoldMS}, {"start_mode", &cfg.StartMode}, {"modes", &cfg.Modes},
		{"letters", &letters}, {"one", &cfg.One}, {"zero", &cfg.Zero}, {"star", &cfg.Star}, {"roles", &roles},
		{"input", &cfg.Input}, {"status_tty", &cfg.StatusTTY}, {"raw_log", &cfg.RawLog}} {
		if err := set(f.k, f.d); err != nil {
			return nil, fmt.Errorf("%s: key %q: %w", path, f.k, err)
		}
	}
	if letters != nil {
		cfg.Letters = letters
	}
	if roles != nil {
		cfg.Roles = roles
	}
	return cfg, nil
}
