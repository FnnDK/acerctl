package client

import "github.com/godbus/dbus/v5"

// Plain unwraps D-Bus variants (and the nested maps the daemon uses) into
// plain Go values, ready for JSON or simple type switches.
func Plain(v interface{}) interface{} {
	switch typed := v.(type) {
	case dbus.Variant:
		return Plain(typed.Value())
	case map[string]dbus.Variant:
		plain := map[string]interface{}{}
		for key, item := range typed {
			plain[key] = Plain(item)
		}
		return plain
	case map[string]map[string]dbus.Variant:
		plain := map[string]interface{}{}
		for key, item := range typed {
			plain[key] = Plain(item)
		}
		return plain
	case map[string][]interface{}: // a{s(uu)}, the fans' ranges
		plain := map[string]interface{}{}
		for key, item := range typed {
			plain[key] = item
		}
		return plain
	case map[string]map[string]interface{}:
		return typed
	case map[string]interface{}:
		plain := map[string]interface{}{}
		for key, item := range typed {
			plain[key] = Plain(item)
		}
		return plain
	case []map[string]dbus.Variant:
		out := make([]interface{}, len(typed))
		for i, item := range typed {
			out[i] = Plain(item)
		}
		return out
	}
	return v
}

// PlainMap is Plain for values known to be dictionaries; never nil.
func PlainMap(v interface{}) map[string]interface{} {
	plain, _ := Plain(v).(map[string]interface{})
	if plain == nil {
		plain = map[string]interface{}{}
	}
	return plain
}
