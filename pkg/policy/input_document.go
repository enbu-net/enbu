package policy

import "unicode/utf8"

// inputDocument builds the documented JSON-shaped input without serializing it.
// Nil slices remain null, empty slices remain arrays, and optional fields are
// omitted exactly as in the JSON tags. Keep this projection and the JSON parity
// tests in sync when changing the public input types.
func inputDocument(in input) map[string]any {
	r := in.Roster
	roster := map[string]any{
		"devices": policyArray(r.Devices, func(d Device) any {
			return map[string]string{"id": policyString(d.ID), "name": policyString(d.Name)}
		}),
		"bindings": policyArray(r.Bindings, func(b Binding) any {
			fields := map[string]string{grantDeviceKey: policyString(b.Device), grantRoleKey: policyString(b.Role)}
			if b.Env != "" {
				fields[grantEnvKey] = policyString(b.Env)
			}
			return fields
		}),
		"envs": policyArray(r.Envs, func(e Env) any {
			return map[string]any{"id": policyString(e.ID), "labels": policyStrings(e.Labels)}
		}),
	}
	doc := map[string]any{"roster": roster}
	if in.Change != nil {
		doc["change"] = map[string]any{
			"required": policyArray(in.Change.Required, func(r Request) any {
				return map[string]any{grantActionKey: policyString(string(r.Action)), grantTargetKey: policyTarget(r.Target)}
			}),
			"signers": policyStrings(in.Change.Signers),
		}
	}
	return doc
}

func policyString(value string) string {
	// encoding/json replaces each malformed UTF-8 byte with U+FFFD.
	if !utf8.ValidString(value) {
		return string([]rune(value))
	}
	return value
}

func policyArray[T any](items []T, convert func(T) any) any {
	if items == nil {
		return nil
	}
	out := make([]any, len(items))
	for i, item := range items {
		out[i] = convert(item)
	}
	return out
}

func policyStrings(values []string) any {
	if values == nil {
		return nil
	}
	out := make([]string, len(values))
	for i, value := range values {
		out[i] = policyString(value)
	}
	return out
}

func policyTarget(target Target) map[string]string {
	fields := make(map[string]string, 3)
	for _, entry := range [...]struct{ name, value string }{{grantEnvKey, target.Env}, {grantDeviceKey, target.Device}, {grantRoleKey, target.Role}} {
		if entry.value != "" {
			fields[entry.name] = policyString(entry.value)
		}
	}
	return fields
}
