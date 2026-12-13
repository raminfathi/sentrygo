package core

import (
	"os"
	"strings"
	"sync"
)

var envMu sync.Mutex

// UpdateEnvFile updates multiple keys in .env (creating missing keys) and applies them to current process env.
func UpdateEnvFile(updates map[string]string) error {
	envMu.Lock()
	defer envMu.Unlock()

	filePath := ".env"
	var lines []string

	data, err := os.ReadFile(filePath)
	if err == nil {
		// Normalize CRLF to LF
		raw := strings.ReplaceAll(string(data), "\r\n", "\n")
		lines = strings.Split(raw, "\n")
	} else if !os.IsNotExist(err) {
		return err
	}

	remaining := make(map[string]string, len(updates))
	for k, v := range updates {
		// Prevent newline injection in .env values
		cleanVal := strings.ReplaceAll(strings.ReplaceAll(v, "\r", ""), "\n", " ")
		remaining[k] = cleanVal
	}

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		eqIdx := strings.Index(trimmed, "=")
		if eqIdx <= 0 {
			continue
		}
		key := strings.TrimSpace(trimmed[:eqIdx])
		if newVal, exists := remaining[key]; exists {
			lines[i] = key + "=" + newVal
			delete(remaining, key)
		}
	}

	// Append keys that did not exist yet
	for k, v := range remaining {
		lines = append(lines, k+"="+v)
	}

	output := strings.Join(lines, "\n")
	if !strings.HasSuffix(output, "\n") {
		output += "\n"
	}

	if err := os.WriteFile(filePath, []byte(output), 0644); err != nil {
		return err
	}

	// Apply live to current environment variables
	for k, v := range updates {
		cleanVal := strings.ReplaceAll(strings.ReplaceAll(v, "\r", ""), "\n", " ")
		_ = os.Setenv(k, cleanVal)
	}

	return nil
}

// UpdateEnvKey is a convenience wrapper for updating a single key in .env.
func UpdateEnvKey(key, value string) error {
	return UpdateEnvFile(map[string]string{key: value})
}
