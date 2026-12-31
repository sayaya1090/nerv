// Package pluginbundle defines the unsigned artifact.bin layout.
// Check structure only after authenticating the original bytes with pluginmanifest.Verify.
package pluginbundle

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/sayaya1090/nerv/sdk/pluginmanifest"
)

func Identity(m pluginmanifest.Manifest) string { return m.ID + "@" + m.Version }

func files(m pluginmanifest.Manifest) []string {
	names := []string{"server.wasm"}
	if slices.Contains(m.Extensions, "ui.iframe") {
		names = append(names, "frame.html")
	}
	if slices.Contains(m.Extensions, "ui.guide") {
		names = append(names, "guide.json")
	}
	return names
}

// The first WASM custom section names the plugin release. The validated
// v1 ID and version lengths keep both section lengths below 128 bytes.
func identitySection(m pluginmanifest.Manifest) []byte {
	const name = "nerv.plugin"
	payload := append([]byte{byte(len(name))}, name...)
	payload = append(payload, Identity(m)...)
	return append([]byte{0, byte(len(payload))}, payload...)
}

func validate(m pluginmanifest.Manifest, name string, data []byte) error {
	if len(data) == 0 {
		return fmt.Errorf("missing_bundle: %s", name)
	}
	if name == "server.wasm" && (len(data) <= 8 || !bytes.HasPrefix(data, []byte("\x00asm\x01\x00\x00\x00"))) {
		return errors.New("invalid_wasm")
	}
	if name == "server.wasm" && !bytes.HasPrefix(data[8:], identitySection(m)) {
		return errors.New("server_identity_mismatch")
	}
	if name == "frame.html" && !bytes.HasPrefix(data, []byte("<!doctype html><!--"+Identity(m)+"-->")) {
		return errors.New("ui_identity_mismatch")
	}
	if name == "guide.json" {
		if _, err := pluginmanifest.ParseGuide(m, data); err != nil {
			return err
		}
	}
	return nil
}

// Build packages freshly compiled inputs under one immutable release identity.
func Build(m pluginmanifest.Manifest, server, frame []byte) ([]byte, error) {
	return BuildWithGuide(m, server, frame, nil)
}

// BuildWithGuide packages freshly compiled inputs and an optional guide.json
// declaration under one immutable release identity.
func BuildWithGuide(m pluginmanifest.Manifest, server, frame, guide []byte) ([]byte, error) {
	if len(server)+len(frame)+len(guide) > pluginmanifest.MaxArtifact {
		return nil, errors.New("artifact_too_large")
	}
	if !slices.Contains(m.Extensions, "ui.iframe") && len(frame) > 0 {
		return nil, errors.New("undeclared_ui")
	}
	if !slices.Contains(m.Extensions, "ui.guide") && len(guide) > 0 {
		return nil, errors.New("undeclared_guide")
	}
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for _, name := range files(m) {
		data := server
		if name == "server.wasm" && len(server) > 8 {
			data = bytes.Join([][]byte{server[:8], identitySection(m), server[8:]}, nil)
		}
		if name == "frame.html" {
			data = frame
		}
		if name == "guide.json" {
			data = guide
		}
		if err := validate(m, name, data); err != nil {
			return nil, err
		}
		entry, err := w.CreateHeader(&zip.FileHeader{Name: Identity(m) + "/" + name, Method: zip.Store})
		if err != nil {
			return nil, err
		}
		if _, err = entry.Write(data); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	if out.Len() > pluginmanifest.MaxArtifact {
		return nil, errors.New("artifact_too_large")
	}
	return out.Bytes(), nil
}

// Inspect rejects extra, duplicate, compressed or redirected entries without
// extracting paths to disk. It does not grant execution or validate WASM imports.
func Inspect(m pluginmanifest.Manifest, raw []byte) (map[string][]byte, error) {
	if len(raw) > pluginmanifest.MaxArtifact {
		return nil, errors.New("artifact_too_large")
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != m.SHA256 {
		return nil, pluginmanifest.ErrIntegrity
	}
	r, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	names := files(m)
	if err != nil || len(r.File) != len(names) {
		return nil, errors.New("invalid_bundle_entries")
	}
	result := make(map[string][]byte)
	remaining := int64(pluginmanifest.MaxArtifact)
	for i, f := range r.File {
		name := names[i]
		if f.Name != Identity(m)+"/"+name || !f.Mode().IsRegular() || f.Method != zip.Store || f.UncompressedSize64 > uint64(remaining) {
			return nil, fmt.Errorf("invalid_entry: expected %s/%s", Identity(m), name)
		}
		reader, err := f.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(reader, remaining+1))
		reader.Close()
		if err != nil || int64(len(data)) > remaining {
			return nil, errors.New("invalid_entry_data")
		}
		if err := validate(m, name, data); err != nil {
			return nil, err
		}
		remaining -= int64(len(data))
		result[name] = data
	}
	return result, nil
}
