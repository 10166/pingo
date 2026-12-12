//go:build windows

package windows

import (
	"errors"
	"os"
	"testing"

	"golang.org/x/sys/windows/registry"
)

// Explicit opt-in. Never overwrite a user's existing registration or approval.
func TestLiveLoginRegistration(t *testing.T) {
	if os.Getenv("PINGO_TEST_LOGIN") != "1" {
		t.Skip("set PINGO_TEST_LOGIN=1 to test Run registration")
	}
	for _, path := range []string{runPath, approvedPath} {
		k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
		if errors.Is(err, registry.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = k.GetValue(loginName, nil)
		k.Close()
		if !errors.Is(err, registry.ErrNotExist) {
			t.Skip("existing login value")
		}
	}
	item := loginItem{}
	t.Cleanup(func() {
		if err := item.SetEnabled(false); err != nil {
			t.Error(err)
		}
		if err := removeLoginValue(approvedPath); err != nil {
			t.Error(err)
		}
	})
	if err := item.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	if ok, err := item.IsEnabled(); !ok || err != nil {
		t.Fatal(ok, err)
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, approvedPath, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	if err := k.SetBinaryValue(loginName, []byte{3, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}); err != nil {
		t.Fatal(err)
	}
	if ok, err := item.IsEnabled(); ok || err != nil {
		t.Fatal(ok, err)
	}
	if err := item.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	if ok, err := item.IsEnabled(); ok || err != nil {
		t.Fatal(ok, err)
	}
}
