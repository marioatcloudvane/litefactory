package config

import (
	"reflect"
	"strings"
)

// LiveKeys are the config.yaml keys a running daemon applies when the file is
// reloaded. Every other key only takes effect after a restart.
var LiveKeys = []string{
	"tiers",
	"agents.claude.model_tier",
	"agents.codex.model_tier",
	"settings.poll_interval_minutes",
	"settings.webhook_sweep_minutes",
	"settings.webhook_healthy_minutes",
}

// ReloadDiff compares the configuration a daemon runs with against a newly
// loaded one. live names the changed [LiveKeys]; restart names every other
// changed key, by its YAML path, down to the first key that differs.
func ReloadDiff(running, next *Config) (live, restart []string) {
	isLive := make(map[string]bool, len(LiveKeys))
	for _, key := range LiveKeys {
		isLive[key] = true
	}
	var walk func(path string, a, b reflect.Value)
	walk = func(path string, a, b reflect.Value) {
		if isLive[path] {
			if !reflect.DeepEqual(a.Interface(), b.Interface()) {
				live = append(live, path)
			}
			return
		}
		if a.Kind() == reflect.Pointer && !a.IsNil() && !b.IsNil() {
			a, b = a.Elem(), b.Elem()
		}
		if a.Kind() != reflect.Struct {
			if !reflect.DeepEqual(a.Interface(), b.Interface()) {
				restart = append(restart, path)
			}
			return
		}
		for i := range a.NumField() {
			field := a.Type().Field(i)
			if !field.IsExported() {
				continue
			}
			name, _, _ := strings.Cut(field.Tag.Get("yaml"), ",")
			if name == "-" {
				continue
			}
			if name == "" {
				name = strings.ToLower(field.Name)
			}
			if path != "" {
				name = path + "." + name
			}
			walk(name, a.Field(i), b.Field(i))
		}
	}
	walk("", reflect.ValueOf(running).Elem(), reflect.ValueOf(next).Elem())
	return live, restart
}
