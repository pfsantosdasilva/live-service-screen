package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "live.db")
	first, err := lock(path, false)
	if err != nil {
		t.Fatal(err)
	}
	second, err := lock(path, false)
	if err != nil {
		t.Fatalf("second shared lock: %v", err)
	}
	if f, err := lock(path, true); !errors.Is(err, ErrInUse) {
		if err == nil {
			_ = f.Close()
		}
		t.Errorf("exclusive lock beside shared ones = %v, want ErrInUse", err)
	}
	if err := errors.Join(first.Close(), second.Close()); err != nil {
		t.Fatal(err)
	}
	alone, err := lock(path, true)
	if err != nil {
		t.Fatalf("exclusive lock after the others closed: %v", err)
	}
	if err := alone.Close(); err != nil {
		t.Error(err)
	}
}
