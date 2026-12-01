package storage

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Object describes a successfully stored file.
type Object struct {
	// Path is the provider-relative storage key (never expose to clients).
	Path string
	Size int64
}

// Storage abstracts media blob persistence so providers can be swapped later.
type Storage interface {
	// Save streams content to storage under the given relative path.
	Save(ctx context.Context, relativePath string, r io.Reader) (*Object, error)
	// Open returns a reader for a previously saved object.
	Open(ctx context.Context, relativePath string) (io.ReadCloser, error)
	// Delete removes a previously saved object. Missing files are not an error.
	Delete(ctx context.Context, relativePath string) error
}

// Local stores files on the local filesystem under a root directory.
type Local struct {
	root string
}

// NewLocal creates a local filesystem storage rooted at rootDir.
// The directory is created if it does not exist.
func NewLocal(rootDir string) (*Local, error) {
	rootDir = strings.TrimSpace(rootDir)
	if rootDir == "" {
		return nil, fmt.Errorf("upload directory is required")
	}
	abs, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, fmt.Errorf("resolve upload directory: %w", err)
	}
	if err := os.MkdirAll(abs, 0o750); err != nil {
		return nil, fmt.Errorf("create upload directory: %w", err)
	}
	return &Local{root: abs}, nil
}

// Root returns the absolute local storage root.
func (l *Local) Root() string {
	return l.root
}

// Save writes the reader to root/relativePath using a temp file then rename.
func (l *Local) Save(ctx context.Context, relativePath string, r io.Reader) (*Object, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fullPath, err := l.safePath(relativePath)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o750); err != nil {
		return nil, fmt.Errorf("create media directory: %w", err)
	}

	tmp, err := os.CreateTemp(filepath.Dir(fullPath), ".upload-*")
	if err != nil {
		return nil, fmt.Errorf("create temp upload file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		_ = tmp.Close()
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	written, err := io.Copy(tmp, readerWithContext(ctx, r))
	if err != nil {
		return nil, fmt.Errorf("write upload file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return nil, fmt.Errorf("sync upload file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("close upload file: %w", err)
	}

	if err := os.Rename(tmpName, fullPath); err != nil {
		return nil, fmt.Errorf("finalize upload file: %w", err)
	}
	cleanup = false

	return &Object{Path: relativePath, Size: written}, nil
}

// Open opens a stored file for reading.
func (l *Local) Open(ctx context.Context, relativePath string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fullPath, err := l.safePath(relativePath)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(fullPath)
	if err != nil {
		return nil, fmt.Errorf("open stored media: %w", err)
	}
	return f, nil
}

// Delete removes a stored file. Missing files are ignored.
func (l *Local) Delete(ctx context.Context, relativePath string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	fullPath, err := l.safePath(relativePath)
	if err != nil {
		return err
	}
	if err := os.Remove(fullPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("delete stored media: %w", err)
	}
	return nil
}

func (l *Local) safePath(relativePath string) (string, error) {
	relativePath = strings.TrimSpace(relativePath)
	if relativePath == "" {
		return "", fmt.Errorf("storage path is required")
	}
	if filepath.IsAbs(relativePath) {
		return "", fmt.Errorf("storage path must be relative")
	}
	clean := filepath.Clean(relativePath)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("invalid storage path")
	}
	full := filepath.Join(l.root, clean)
	rel, err := filepath.Rel(l.root, full)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", fmt.Errorf("storage path escapes upload directory")
	}
	return full, nil
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func readerWithContext(ctx context.Context, r io.Reader) io.Reader {
	return &ctxReader{ctx: ctx, r: r}
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
