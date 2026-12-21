// Package secrets stores task credentials in the desktop keyring.
package secrets

import (
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"

	"github.com/zalando/go-keyring"
)

const servicePrefix = "io.github.jvzantvoort.admingui/"

// Store is the small keyring surface used by admingui.
type Store interface {
	Get(project, key string) (string, error)
	Set(project, key, value string) error
	Delete(project, key string) error
	List(project string) ([]string, error)
}

type keyringStore struct{}

// New returns a GNOME Keyring-backed store. go-keyring uses Secret Service on
// Linux and the native credential store on other supported platforms.
func New() Store { return keyringStore{} }

func (keyringStore) Get(project, key string) (string, error) {
	value, err := keyring.Get(service(project), key)
	if err != nil {
		if isCollectionUnlockError(err) {
			if fallback, fallbackErr := secretToolGet(project, key); fallbackErr == nil {
				return fallback, nil
			}
		}
		return "", fmt.Errorf("read secret %q: %w", key, err)
	}
	return value, nil
}

func (keyringStore) Set(project, key, value string) error {
	if value == "" {
		return errors.New("secret value cannot be empty")
	}
	if err := keyring.Set(service(project), key, value); err != nil {
		if isCollectionUnlockError(err) {
			if fallbackErr := secretToolSet(project, key, value); fallbackErr == nil {
				return nil
			}
		}
		return fmt.Errorf("store secret %q: %w", key, err)
	}
	return nil
}

func (keyringStore) Delete(project, key string) error {
	if err := keyring.Delete(service(project), key); err != nil {
		if isCollectionUnlockError(err) {
			if fallbackErr := secretToolDelete(project, key); fallbackErr == nil {
				return nil
			}
		}
		return fmt.Errorf("delete secret %q: %w", key, err)
	}
	return nil
}

func (keyringStore) List(project string) ([]string, error) {
	keys, err := keyring.ListUsers(service(project))
	if err != nil {
		if isCollectionUnlockError(err) {
			if fallback, fallbackErr := secretToolList(project); fallbackErr == nil {
				return fallback, nil
			}
		}
		return nil, fmt.Errorf("list secrets: %w", err)
	}
	slices.Sort(keys)
	return keys, nil
}

func service(project string) string { return servicePrefix + project }

func isCollectionUnlockError(err error) bool {
	return strings.Contains(err.Error(), "failed to unlock correct collection")
}

func secretToolGet(project, key string) (string, error) {
	out, err := exec.Command("secret-tool", "lookup", "service", service(project), "username", key).Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(string(out), "\n"), nil
}

func secretToolSet(project, key, value string) error {
	cmd := exec.Command("secret-tool", "store", "--label="+fmt.Sprintf("admingui secret %q", key),
		"service", service(project), "username", key)
	cmd.Stdin = strings.NewReader(value)
	return cmd.Run()
}

func secretToolDelete(project, key string) error {
	return exec.Command("secret-tool", "clear", "service", service(project), "username", key).Run()
}

func secretToolList(project string) ([]string, error) {
	out, err := exec.Command("secret-tool", "search", "--all", "service", service(project)).Output()
	if err != nil {
		return nil, err
	}
	var keys []string
	for _, line := range strings.Split(string(out), "\n") {
		key, ok := strings.CutPrefix(line, "username: ")
		if ok {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)
	return slices.Compact(keys), nil
}
