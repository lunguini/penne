package config

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"

	"github.com/tailscale/hujson"
)

// A layer is settings set over the user's for one place (a project's
// .penne/settings.json, a workspace): a JSON object of the keys it sets.

// ParseLayer reads a layer's file: an object, with comments and trailing
// commas allowed.
func ParseLayer(b []byte) (json.RawMessage, error) {
	plain, err := hujson.Standardize(slices.Clone(b))
	if err != nil {
		return nil, err
	}
	var obj map[string]any
	if err := json.Unmarshal(plain, &obj); err != nil {
		return nil, err
	}
	if obj == nil {
		return nil, errors.New("settings must be an object")
	}
	return json.Marshal(obj)
}

// layered is the layers' keys merged, a later layer's on top.
func layered(layers []json.RawMessage) ([]change, error) {
	top := map[string]any{}
	for _, l := range layers {
		if len(l) == 0 {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal(l, &obj); err != nil {
			return nil, err
		}
		for _, c := range diff(map[string]any{}, obj, nil) {
			c.applyTo(top)
		}
	}
	return diff(map[string]any{}, top, nil), nil
}

// Overlay is base with the layers' keys on top, in order: objects merge
// key by key, any other value replaces base's.
func Overlay(base Settings, layers ...json.RawMessage) (Settings, error) {
	changes, err := layered(layers)
	if err != nil || len(changes) == 0 {
		return base, err
	}
	obj, err := asObject(base)
	if err != nil {
		return Settings{}, err
	}
	for _, c := range changes {
		c.applyTo(obj)
	}
	return fromObject(obj)
}

// Underlay is what of cfg (the settings in use, layers included) is the
// user's own: every key the layers set that still has the layers' value
// goes back to base's (the user's file), or away when base has none. A
// key changed since (in the settings page, say) is the user's.
func Underlay(cfg, base Settings, layers ...json.RawMessage) (Settings, error) {
	changes, err := layered(layers)
	if err != nil || len(changes) == 0 {
		return cfg, err
	}
	obj, err := asObject(cfg)
	if err != nil {
		return Settings{}, err
	}
	user, err := asObject(base)
	if err != nil {
		return Settings{}, err
	}
	for _, c := range changes {
		if v, ok := valueAt(obj, c.path); !ok || !reflect.DeepEqual(v, c.value) {
			continue
		}
		if v, ok := valueAt(user, c.path); ok {
			change{path: c.path, value: v}.applyTo(obj)
		} else {
			change{path: c.path, remove: true}.applyTo(obj)
		}
	}
	return fromObject(obj)
}

func valueAt(obj map[string]any, path []string) (any, bool) {
	for _, k := range path[:len(path)-1] {
		sub, ok := obj[k].(map[string]any)
		if !ok {
			return nil, false
		}
		obj = sub
	}
	v, ok := obj[path[len(path)-1]]
	return v, ok
}

func fromObject(obj map[string]any) (Settings, error) {
	raw, err := json.Marshal(obj)
	if err != nil {
		return Settings{}, err
	}
	var s Settings
	return s, json.Unmarshal(raw, &s)
}
