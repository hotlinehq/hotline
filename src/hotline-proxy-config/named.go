package proxyconfig

import (
	"io/fs"
	"path/filepath"
	"time"
)

// NamedFiles are a config, its specs and its overlays held in memory, each
// by the path the config names it with, as the control plane sends them
// (Peter, 2026-12-20). A name is found however the config writes it:
// "./specs/a.yaml" and "specs/a.yaml" are the same file.
type NamedFiles map[string][]byte

// Named holds each file under its cleaned name.
func Named(files map[string][]byte) NamedFiles {
	named := NamedFiles{}
	for name, data := range files {
		named[filepath.Clean(name)] = data
	}
	return named
}

// ReadFile gives the file named name, or fs.ErrNotExist.
func (n NamedFiles) ReadFile(name string) ([]byte, error) {
	data, held := n[filepath.Clean(name)]
	if !held {
		return nil, &fs.PathError{Op: "read", Path: name, Err: fs.ErrNotExist}
	}
	return data, nil
}

// Stat describes the file named name, or gives fs.ErrNotExist.
func (n NamedFiles) Stat(name string) (fs.FileInfo, error) {
	data, held := n[filepath.Clean(name)]
	if !held {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrNotExist}
	}
	return namedInfo{name: filepath.Base(name), size: int64(len(data))}, nil
}

// namedInfo describes a file held in memory: its name and size only.
type namedInfo struct {
	name string
	size int64
}

func (i namedInfo) Name() string     { return i.name }
func (i namedInfo) Size() int64      { return i.size }
func (namedInfo) Mode() fs.FileMode  { return 0o444 }
func (namedInfo) ModTime() time.Time { return time.Time{} }
func (namedInfo) IsDir() bool        { return false }
func (namedInfo) Sys() any           { return nil }
