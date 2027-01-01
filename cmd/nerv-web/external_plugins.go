package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"github.com/sayaya1090/nerv/internal/adapter/web"
	"github.com/sayaya1090/nerv/sdk/pluginmanifest"
)

// Trusted host input, kept separate from publisher-controlled dist directories.
type servicePin struct {
	connected  bool
	Workspace  string            `json:"workspace"`
	Repository string            `json:"repository"`
	Connector  string            `json:"connector,omitempty"`
	Target     string            `json:"target,omitempty"`
	Workflow   string            `json:"workflow,omitempty"`
	Operations []string          `json:"operations,omitempty"`
	Publish    []string          `json:"publish,omitempty"`
	Subscribe  []string          `json:"subscribe,omitempty"`
	Select     map[string]string `json:"select,omitempty"`
}
type releasePin struct {
	Services     []servicePin      `json:"services,omitempty"`
	Projection   string            `json:"projection,omitempty"`
	ID           string            `json:"id"`
	Source       string            `json:"source"`
	Version      string            `json:"version"`
	KeyID        string            `json:"key_id"`
	PublicKey    ed25519.PublicKey `json:"public_key"`
	ManifestHash string            `json:"manifest_sha256"`
	Directory    string            `json:"directory"`
}

func readReleaseFile(path string, max int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > max {
		return nil, errors.New("invalid plugin file")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, max+1))
	if err != nil || int64(len(data)) > max {
		return nil, errors.New("invalid plugin size")
	}
	return data, nil
}

func (p releasePin) load(ctx context.Context, s *web.Server) error {
	if !filepath.IsAbs(p.Directory) {
		return errors.New("absolute plugin directory required")
	}
	raw, err := readReleaseFile(filepath.Join(p.Directory, "manifest.json"), pluginmanifest.MaxManifest)
	if err != nil {
		return err
	}
	if fmt.Sprintf("%x", sha256.Sum256(raw)) != p.ManifestHash {
		return pluginmanifest.ErrIntegrity
	}
	sig, err := readReleaseFile(filepath.Join(p.Directory, "manifest.sig"), ed25519.SignatureSize)
	if err != nil {
		return err
	}
	bundle, err := readReleaseFile(filepath.Join(p.Directory, "artifact.bin"), pluginmanifest.MaxArtifact)
	if err != nil {
		return err
	}
	return s.LoadExternal(ctx, pluginmanifest.Pin{Projection: p.Projection, ID: p.ID, Source: p.Source, KeyID: p.KeyID, PublicKey: p.PublicKey}, p.Version, raw, sig, bundle)
}

type releaseSet map[string]releasePin

func readPins(path string) (releaseSet, error) {
	data, err := readReleaseFile(path, 64<<10)
	if err != nil {
		return nil, err
	}
	var list []releasePin
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&list) != nil || dec.Decode(new(any)) != io.EOF || list == nil || len(list) > 32 {
		return nil, errors.New("invalid external plugin catalog")
	}
	pins := releaseSet{}
	seen := map[[3]string]bool{}
	for _, p := range list {
		key := p.ID + "@" + p.Version
		if _, ok := pins[key]; ok || p.ID == "" || p.Version == "" {
			return nil, errors.New("invalid or duplicate pin")
		}
		for _, v := range p.Services {
			k := [3]string{v.Workspace, v.Repository, p.ID}
			if seen[k] || v.Workspace == "" || v.Repository == "" || (v.Connector == "") != (v.Target == "") {
				return nil, errors.New("invalid service grant")
			}
			seen[k] = true
		}
		pins[key] = p
	}
	return pins, nil
}

// Revoke first, including on unreadable host policy. Keep unchanged instances
// and never transfer a workspace approval to a replacement generation.
func (loaded releaseSet) sync(ctx context.Context, s *web.Server, want releaseSet) {
	// A remote or a host grant can change without a catalog edit. Do not
	// refresh unchanged policies, since that would discard their event IDs.
	readers := map[[3]string]web.ServiceConnector{}
	check, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	want = maps.Clone(want)
	for key, p := range want {
		p.Services = slices.Clone(p.Services)
		for i := range p.Services {
			v := &p.Services[i]
			if v.Connector == "" {
				continue
			}
			reader := s.SourceReader(check, v.Workspace, v.Repository, v.Connector, v.Target, v.Workflow)
			v.connected = reader != nil
			readers[[3]string{v.Workspace, v.Repository, p.ID}] = reader
		}
		want[key] = p
	}
	if reflect.DeepEqual(loaded, want) {
		return
	}
	scopes := map[[2]string]map[string]web.ServiceGrant{}
	dirty := map[[2]string]bool{}
	mark := func(p releasePin) {
		for _, v := range p.Services {
			dirty[[2]string{v.Workspace, v.Repository}] = true
		}
	}
	for id, p := range loaded {
		if !reflect.DeepEqual(p, want[id]) {
			mark(p)
			mark(want[id])
		}
	}
	for k := range dirty {
		_ = s.ConfigureServices(k[0], k[1], nil)
	}
	for id, old := range loaded {
		p, ok := want[id]
		if !ok || p.Projection != old.Projection || p.ManifestHash != old.ManifestHash || p.Version != old.Version || p.Source != old.Source || p.KeyID != old.KeyID || !bytes.Equal(p.PublicKey, old.PublicKey) || p.Directory != old.Directory {
			s.UnloadExternal(old.ID, old.Version)
			delete(loaded, id)
		}
	}
	for id, p := range want {
		if _, ok := loaded[id]; ok {
			loaded[id] = p
			continue
		}
		if err := p.load(ctx, s); err != nil {
			log.Printf("external plugin %q rejected: %v", id, err)
			continue
		}
		loaded[id] = p
		mark(p)
	}
	for _, p := range loaded {
		for _, v := range p.Services {
			k := [2]string{v.Workspace, v.Repository}
			if !dirty[k] {
				continue
			}
			if scopes[k] == nil {
				scopes[k] = map[string]web.ServiceGrant{}
			}
			g := web.ServiceGrant{ManifestSHA256: p.ManifestHash, Operations: v.Operations, Select: v.Select, Publish: v.Publish, Subscribe: v.Subscribe}
			if v.Connector != "" {
				g.Connector = readers[[3]string{k[0], k[1], p.ID}]
			}
			scopes[k][p.ID] = g
		}
	}
	for k, g := range scopes {
		if err := s.ConfigureServices(k[0], k[1], g); err != nil {
			log.Printf("external service policy rejected: %v", err)
		}
	}
}

func watchPlugins(ctx context.Context, s *web.Server, path string) {
	loaded := releaseSet{}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		pins, err := readPins(path)
		if err != nil {
			log.Printf("external plugin catalog rejected: %v", err)
		}
		loaded.sync(ctx, s, pins)
		select {
		case <-ctx.Done():
			loaded.sync(ctx, s, nil)
			return
		case <-ticker.C:
		}
	}
}
