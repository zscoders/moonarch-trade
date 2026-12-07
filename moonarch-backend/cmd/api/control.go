package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// The API creates the local capability once. An atomic link also handles
// simultaneous starts. Only the two service containers mount the volume.
func controlKey() (string, error) {
	if v := os.Getenv("MOONARCH_CONTROL_TOKEN"); v != "" {
		if len(v) < 32 {
			return "", errors.New("control token too short")
		}
		return v, nil
	}
	path := os.Getenv("MOONARCH_CONTROL_TOKEN_FILE")
	if path == "" {
		return "", nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		f, err := os.CreateTemp(filepath.Dir(path), ".key-")
		if err != nil {
			return "", err
		}
		defer os.Remove(f.Name())
		token := make([]byte, 32)
		_, err = rand.Read(token)
		if err == nil {
			_, err = f.WriteString(hex.EncodeToString(token))
		}
		if err == nil {
			err = f.Chmod(0444)
		}
		closeErr := f.Close()
		if err != nil {
			return "", err
		}
		if closeErr != nil {
			return "", closeErr
		}
		if err = os.Link(f.Name(), path); err != nil && !errors.Is(err, os.ErrExist) {
			return "", err
		}
		b, err = os.ReadFile(path)
		if err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	}
	v := strings.TrimSpace(string(b))
	if len(v) < 32 {
		return "", errors.New("invalid stored control token")
	}
	return v, nil
}
