package main

import (
	"crypto/sha256"
	"fmt"
	"hash"
	"os"
	"path/filepath"
	"strings"
)

// pv5kDownload is the file receiver behind one provisioning deployment session.
// The caller owns the session and must abort it when the client disconnects.
type pv5kDownload struct {
	file        *os.File
	destination string
	expected    int64
	written     int64
	digest      hash.Hash
}

func beginPV5KDownload(directory, name string, size int64) (*pv5kDownload, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `<>:"/\|?*`) ||
		strings.TrimRight(name, ". ") != name || strings.ContainsFunc(name, func(r rune) bool { return r < 32 }) {
		return nil, fmt.Errorf("invalid application bundle name %q", name)
	}
	if size <= 0 || size > 1<<31-1 {
		return nil, fmt.Errorf("invalid application bundle size %d", size)
	}
	file, err := os.CreateTemp(directory, ".pv5k-download-*.partial")
	if err != nil {
		return nil, err
	}
	// Keep a distinct destination per session, even if two clients use the same name.
	id := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(file.Name()), ".pv5k-download-"), ".partial")
	return &pv5kDownload{file: file, destination: filepath.Join(directory, id+"-"+name),
		expected: size, digest: sha256.New()}, nil
}

// appendBlock returns the published path and SHA-256 only when the final block
// agrees with the announced size. Earlier blocks exist only in the staging file.
func (d *pv5kDownload) appendBlock(data []byte, first, last bool) (path, digest string, err error) {
	if d.file == nil {
		return "", "", fmt.Errorf("download session is closed")
	}
	remaining := d.expected - d.written
	if len(data) == 0 || first != (d.written == 0) || int64(len(data)) > remaining ||
		last != (int64(len(data)) == remaining) {
		d.abort()
		return "", "", fmt.Errorf("application block flags or length do not match transfer state")
	}
	if _, err := d.file.Write(data); err != nil {
		d.abort()
		return "", "", err
	}
	_, _ = d.digest.Write(data)
	d.written += int64(len(data))
	if !last {
		return "", "", nil
	}
	if err := d.file.Sync(); err != nil {
		d.abort()
		return "", "", err
	}
	pending := d.file.Name()
	err = d.file.Close()
	d.file = nil
	if err == nil {
		err = os.Rename(pending, d.destination)
	}
	if err != nil {
		_ = os.Remove(pending)
		return "", "", err
	}
	return d.destination, fmt.Sprintf("%x", d.digest.Sum(nil)), nil
}

func (d *pv5kDownload) abort() {
	if d.file != nil {
		pending := d.file.Name()
		_ = d.file.Close()
		_ = os.Remove(pending)
		d.file = nil
	}
}
