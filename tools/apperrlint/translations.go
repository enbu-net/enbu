package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// inspectTranslations checks the error_<code> messages of the web UI's
// Paraglide message files against the codes the Go code defines.
func inspectTranslations(root string, codes map[string]string) ([]string, error) {
	load := func(locale string) (map[string]string, error) {
		path := filepath.Join(root, "web", "messages", locale+".json")
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var all map[string]any
		if err := json.Unmarshal(data, &all); err != nil {
			return nil, err
		}
		messages := make(map[string]string)
		for key, value := range all {
			text, isText := value.(string)
			if code, ok := strings.CutPrefix(key, "error_"); ok && isText {
				messages[code] = text
			}
		}
		return messages, nil
	}
	en, err := load("en")
	if err != nil {
		return nil, err
	}
	ja, err := load("ja")
	if err != nil {
		return nil, err
	}
	var violations []string
	for _, code := range codes {
		enMessage, enOK := en[code]
		jaMessage, jaOK := ja[code]
		if !enOK || !jaOK {
			violations = append(violations, fmt.Sprintf("web/messages: code %q must have en and ja error_ messages", code))
			continue
		}
		if strings.Join(placeholders(enMessage), ",") != strings.Join(placeholders(jaMessage), ",") {
			violations = append(violations, fmt.Sprintf("web/messages: code %q has mismatched placeholders", code))
		}
	}
	for code := range en {
		if !containsCode(codes, code) {
			violations = append(violations, fmt.Sprintf("web/messages/en.json: unknown code %q", code))
		}
	}
	for code := range ja {
		if !containsCode(codes, code) {
			violations = append(violations, fmt.Sprintf("web/messages/ja.json: unknown code %q", code))
		}
	}
	return violations, nil
}

func placeholders(message string) []string {
	matches := placeholderPattern.FindAllStringSubmatch(message, -1)
	values := make([]string, 0, len(matches))
	for _, match := range matches {
		values = append(values, match[1])
	}
	sort.Strings(values)
	return values
}

func containsCode(codes map[string]string, value string) bool {
	for _, code := range codes {
		if code == value {
			return true
		}
	}
	return false
}
