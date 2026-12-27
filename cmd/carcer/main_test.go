package main

import (
	"path/filepath"
	"testing"
)

func TestOnlyOneCarcerServes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	unlock, err := lock(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lock(path); err == nil {
		t.Error("a second carcer could start")
	}
	unlock()
	if unlock, err = lock(path); err != nil {
		t.Errorf("the lock outlived its holder: %v", err)
	} else {
		unlock()
	}
}
