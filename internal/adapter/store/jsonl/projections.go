package jsonl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var (
	_ port.ArtifactStore = (*Store)(nil)
	_ port.DossierStore  = (*Store)(nil)
)

var ErrInvalidArtifactURI = errors.New("invalid or unsafe artifact_uri")

// canonicalArtifactURIRe enforces `<domain>/<segment>[/<segment>...]`, rejecting leading slashes,
// `..` traversal segments, backslashes, or single-segment names.
var canonicalArtifactURIRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*(/[A-Za-z0-9][A-Za-z0-9_.-]*)+$`)

// ValidateArtifactURI ensures uri cannot traverse outside `<root>/hub/<zone>/`.
func ValidateArtifactURI(uri string) error {
	if strings.Contains(uri, "..") || !canonicalArtifactURIRe.MatchString(uri) {
		return fmt.Errorf("%w: %q", ErrInvalidArtifactURI, uri)
	}
	return nil
}

// Publish validates rec.ArtifactURI, enforces strict `<root>/hub/<origin_zone>/` path containment,
// writes the physical deliverable file when Content is provided, and appends artifact.published.
func (s *Store) Publish(ctx context.Context, rec port.ArtifactRecord) error {
	if !rec.OriginZone.Valid() {
		return zone.ErrInvalidZone
	}
	if err := ValidateArtifactURI(rec.ArtifactURI); err != nil {
		return err
	}
	if rec.Version <= 0 {
		nextV, err := s.NextVersion(ctx, rec.OriginZone, rec.ArtifactURI)
		if err != nil {
			return err
		}
		rec.Version = nextV
	}
	if rec.Content != "" {
		ext := "deliverable.md"
		if strings.Contains(rec.Kind, "json") {
			ext = "output.json"
		}
		zoneRoot := filepath.Clean(filepath.Join(s.root, "hub", string(rec.OriginZone)))
		rel := filepath.Join("hub", string(rec.OriginZone), filepath.FromSlash(rec.ArtifactURI), fmt.Sprintf("v%d", rec.Version), ext)
		full := filepath.Clean(filepath.Join(s.root, rel))
		if !strings.HasPrefix(full, zoneRoot+string(filepath.Separator)) {
			return fmt.Errorf("%w: resolved path %q escapes zone hub root", ErrInvalidArtifactURI, full)
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(full, []byte(rec.Content), 0o600); err != nil {
			return err
		}
		if rec.Path == "" {
			rec.Path = filepath.ToSlash(rel)
		}
	}
	stored := rec
	stored.Content = ""
	b, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	_, err = s.AppendGlobal(ctx, rec.OriginZone, ledger.Event{
		Type:   ledger.ArtifactPublished,
		CaseID: rec.SourceCaseID,
		Zone:   rec.OriginZone,
		Actor:  ledger.Actor{Kind: "seat", ID: rec.ProducerSeat},
		Data:   b,
	})
	return err
}

// NextVersion computes max(existing version) + 1 for artifactURI in targetZone so artifacts stay immutable.
func (s *Store) NextVersion(ctx context.Context, targetZone zone.Zone, artifactURI string) (int, error) {
	evs, err := s.ReadGlobal(ctx, zone.Secure, targetZone, 0)
	if err != nil {
		return 0, err
	}
	maxVer := 0
	for _, ev := range evs {
		if ev.Type == ledger.ArtifactPublished {
			var rec port.ArtifactRecord
			if json.Unmarshal(ev.Data, &rec) == nil && rec.ArtifactURI == artifactURI && rec.Version > maxVer {
				maxVer = rec.Version
			}
		}
	}
	return maxVer + 1, nil
}

// ListVisible returns all canonical artifacts visible to readerZone:
//   - readerZone == Open: reads ONLY ledger/open/global.jsonl.
//   - readerZone == Secure: reads both ledger/secure/global.jsonl and ledger/open/global.jsonl.
func (s *Store) ListVisible(ctx context.Context, readerZone zone.Zone) ([]port.ArtifactRecord, error) {
	if !readerZone.Valid() {
		return nil, zone.ErrInvalidZone
	}
	zones := []zone.Zone{zone.Open}
	if readerZone == zone.Secure {
		zones = []zone.Zone{zone.Secure, zone.Open}
	}

	var out []port.ArtifactRecord
	staleKeys := make(map[string]bool)
	for _, z := range zones {
		evs, err := s.ReadGlobal(ctx, readerZone, z, 0)
		if err != nil {
			return nil, err
		}
		for _, ev := range evs {
			switch ev.Type {
			case ledger.ArtifactPublished:
				var rec port.ArtifactRecord
				if err := json.Unmarshal(ev.Data, &rec); err != nil {
					return nil, err
				}
				if rec.PublishedAt.IsZero() && !ev.TS.IsZero() {
					rec.PublishedAt = ev.TS
				}
				out = append(out, rec)
			case ledger.ArtifactStaleMarked:
				var p struct {
					ArtifactURI string `json:"artifact_uri"`
					Version     int    `json:"version"`
				}
				if json.Unmarshal(ev.Data, &p) == nil {
					staleKeys[fmt.Sprintf("%s:%s@v%d", z, p.ArtifactURI, p.Version)] = true
				}
			}
		}
	}
	for i := range out {
		key := fmt.Sprintf("%s:%s@v%d", out[i].OriginZone, out[i].ArtifactURI, out[i].Version)
		if staleKeys[key] {
			out[i].Stale = true
		}
	}
	return out, nil
}

// Lookup finds a specific versioned artifact visible to readerZone.
func (s *Store) Lookup(ctx context.Context, readerZone zone.Zone, uriWithVersion string) (port.ArtifactRecord, bool, error) {
	list, err := s.ListVisible(ctx, readerZone)
	if err != nil {
		return port.ArtifactRecord{}, false, err
	}
	targetURI, targetVer := parseVersionedURI(uriWithVersion)
	for i := len(list) - 1; i >= 0; i-- {
		rec := list[i]
		if rec.ArtifactURI == uriWithVersion || (rec.ArtifactURI == targetURI && (targetVer == 0 || rec.Version == targetVer)) {
			return rec, true, nil
		}
	}
	return port.ArtifactRecord{}, false, nil
}

// ReadContent resolves a visible canonical artifact and returns its stored bytes from <root>/<rec.Path>.
func (s *Store) ReadContent(ctx context.Context, readerZone zone.Zone, uriWithVersion string) ([]byte, port.ArtifactRecord, error) {
	rec, found, err := s.Lookup(ctx, readerZone, uriWithVersion)
	if err != nil {
		return nil, port.ArtifactRecord{}, err
	}
	if !found {
		return nil, port.ArtifactRecord{}, fmt.Errorf("artifact %q not visible in zone %s", uriWithVersion, readerZone)
	}
	if strings.TrimSpace(rec.Path) == "" {
		return nil, rec, nil
	}
	cleanRel := filepath.Clean(filepath.FromSlash(rec.Path))
	if filepath.IsAbs(cleanRel) || strings.HasPrefix(cleanRel, "..") {
		return nil, port.ArtifactRecord{}, fmt.Errorf("unsafe stored artifact path %q", rec.Path)
	}
	rootClean := filepath.Clean(s.root)
	full := filepath.Clean(filepath.Join(rootClean, cleanRel))
	if !strings.HasPrefix(full, rootClean+string(filepath.Separator)) {
		return nil, port.ArtifactRecord{}, fmt.Errorf("unsafe stored artifact path %q", rec.Path)
	}
	data, err := os.ReadFile(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, rec, nil
		}
		return nil, port.ArtifactRecord{}, err
	}
	return data, rec, nil
}

// ReadRecordPreview reads at most maxBytes of an already-loaded ArtifactRecord directly from `<root>/<rec.Path>`
// without re-scanning the global ledger or loading multi-megabyte files into memory.
func (s *Store) ReadRecordPreview(rec port.ArtifactRecord, maxBytes int) (string, error) {
	if strings.TrimSpace(rec.Path) == "" || maxBytes <= 0 {
		return "", nil
	}
	cleanRel := filepath.Clean(filepath.FromSlash(rec.Path))
	if filepath.IsAbs(cleanRel) || strings.HasPrefix(cleanRel, "..") {
		return "", fmt.Errorf("unsafe stored artifact path %q", rec.Path)
	}
	rootClean := filepath.Clean(s.root)
	full := filepath.Clean(filepath.Join(rootClean, cleanRel))
	if !strings.HasPrefix(full, rootClean+string(filepath.Separator)) {
		return "", fmt.Errorf("unsafe stored artifact path %q", rec.Path)
	}
	f, err := os.Open(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		return "", err
	}
	defer f.Close()

	buf, err := io.ReadAll(io.LimitReader(f, int64(maxBytes+1)))
	if err != nil {
		return "", err
	}
	if len(buf) <= maxBytes {
		return string(buf), nil
	}
	trimmed := buf[:maxBytes]
	for len(trimmed) > 0 && !utf8.Valid(trimmed) {
		trimmed = trimmed[:len(trimmed)-1]
	}
	return string(trimmed) + "\n… (생략)", nil
}

func (s *Store) dossierPath(seatID string, z zone.Zone) (string, error) {
	if !z.Valid() {
		return "", zone.ErrInvalidZone
	}
	clean := filepath.Base(strings.TrimSpace(seatID))
	if clean == "" || clean == "." || clean == ".." || clean != seatID {
		return "", fmt.Errorf("invalid seat_id %q", seatID)
	}
	return filepath.Join(s.root, "dossiers", string(z), clean+".json"), nil
}

func parseVersionedURI(s string) (string, int) {
	base, verPart, ok := strings.Cut(s, "@v")
	if !ok {
		return s, 0
	}
	numStr := verPart
	suffix := ""
	if dot := strings.IndexByte(verPart, '.'); dot >= 0 {
		numStr = verPart[:dot]
		suffix = verPart[dot:]
	}
	v, err := strconv.Atoi(numStr)
	if err != nil {
		return s, 0
	}
	if suffix != "" {
		return base + suffix, v
	}
	return base, v
}
