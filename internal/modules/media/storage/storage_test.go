package storage

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalSaveOpenDelete(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	store, err := NewLocal(root)
	if err != nil {
		t.Fatalf("NewLocal: %v", err)
	}

	payload := []byte("hello-media")
	obj, err := store.Save(context.Background(), "abc123.jpg", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if obj.Size != int64(len(payload)) || obj.Path != "abc123.jpg" {
		t.Fatalf("unexpected object: %+v", obj)
	}

	rc, err := store.Open(context.Background(), "abc123.jpg")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	got, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("got %q", got)
	}

	if err := store.Delete(context.Background(), "abc123.jpg"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "abc123.jpg")); !os.IsNotExist(err) {
		t.Fatalf("expected file removed, stat err=%v", err)
	}
}

func TestLocalRejectsPathTraversal(t *testing.T) {
	t.Parallel()

	store, err := NewLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocal: %v", err)
	}

	_, err = store.Save(context.Background(), "../escape.txt", strings.NewReader("nope"))
	if err == nil {
		t.Fatal("expected path traversal to fail")
	}
}
