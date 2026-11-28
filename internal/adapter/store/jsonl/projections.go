package jsonl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sayaya1090/nerv/internal/core/dossier"
	"github.com/sayaya1090/nerv/internal/core/ledger"
	"github.com/sayaya1090/nerv/internal/core/zone"
	"github.com/sayaya1090/nerv/internal/port"
)

var (
	_ port.ArtifactStore = (*Store)(nil)
	_ port.DossierStore  = (*Store)(nil)
)

// Publish writes the physical deliverable file under <root>/hub/<origin_zone>/<uri>/v<N>/ (when Content is provided)
// and appends an artifact.published fact to the artifact's origin_zone global ledger.
func (s *Store) Publish(ctx context.Context, rec port.ArtifactRecord) error {
	if !rec.OriginZone.Valid() {
		return zone.ErrInvalidZone
	}
	if rec.Version <= 0 {
		rec.Version = 1
	}
	if rec.Content != "" {
		ext := "deliverable.md"
		if strings.Contains(rec.Kind, "json") {
			ext = "output.json"
		}
		rel := filepath.Join("hub", string(rec.OriginZone), filepath.FromSlash(rec.ArtifactURI), fmt.Sprintf("v%d", rec.Version), ext)
		full := filepath.Join(s.root, rel)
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

// ListVisible returns all canonical artifacts visible to readerZone:
//   - readerZone == Open: reads ONLY ledger/open/global.jsonl (physical isolation; secure ledger is never opened).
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
				out = append(out, rec)
			case ledger.ArtifactStaleMarked:
				var p struct {
					ArtifactURI string `json:"artifact_uri"`
					Version     int    `json:"version"`
				}
				if json.Unmarshal(ev.Data, &p) == nil {
					staleKeys[fmt.Sprintf("%s@v%d", p.ArtifactURI, p.Version)] = true
				}
			}
		}
	}
	for i := range out {
		key := fmt.Sprintf("%s@v%d", out[i].ArtifactURI, out[i].Version)
		if staleKeys[key] {
			out[i].Stale = true
		}
	}
	return out, nil
}

// Lookup finds a specific versioned artifact (e.g. "market/competitor-pricing@v2" or
// "specs/team-plan-features@v1.public") visible to readerZone.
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
// Zone isolation is enforced via Lookup(readerZone), so open readers can NEVER access secure artifact files.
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
	full := filepath.Join(s.root, cleanRel)
	data, err := os.ReadFile(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, rec, nil
		}
		return nil, port.ArtifactRecord{}, err
	}
	return data, rec, nil
}

// LoadDossier loads a Seat's RoleDossier snapshot from <root>/dossiers/<zone>/<seatId>.json.
func (s *Store) LoadDossier(_ context.Context, seatID string, z zone.Zone) (*dossier.RoleDossier, error) {
	path, err := s.dossierPath(seatID, z)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var d dossier.RoleDossier
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, err
	}
	return &d, nil
}

// SaveDossier atomically writes a Seat's RoleDossier snapshot under its physically separated Zone folder.
func (s *Store) SaveDossier(_ context.Context, d *dossier.RoleDossier) error {
	if d == nil {
		return errors.New("nil dossier")
	}
	path, err := s.dossierPath(d.SeatID, d.Zone)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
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
