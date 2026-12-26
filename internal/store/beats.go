package store

import (
	"context"
	"math"
	"strconv"
	"strings"

	"github.com/iag/dms/backend/internal/models"
)

// BeatInput is a beat write. Every field is optional on update (nil = keep);
// on create only Name is required.
type BeatInput struct {
	Name       *string  `json:"name"`
	RepID      *string  `json:"repId"`
	Status     *string  `json:"status"`
	Progress   *string  `json:"progress"`
	DistanceKm *float64 `json:"distanceKm"`
}

// BeatStatuses are the states a beat may be in. "planned" is the column default.
var BeatStatuses = []string{"planned", "active", "inactive"}

func (in BeatInput) empty() bool {
	return in.Name == nil && in.RepID == nil && in.Status == nil && in.Progress == nil && in.DistanceKm == nil
}

// applyBeat merges the input onto b, checking each value.
func applyBeat(b *models.Beat, in BeatInput) error {
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			return invalid("a beat needs a name")
		}
		b.Name = name
	}
	if in.RepID != nil {
		b.RepID = strings.TrimSpace(*in.RepID)
	}
	if in.Status != nil {
		s := lower(*in.Status)
		ok := false
		for _, allowed := range BeatStatuses {
			if s == allowed {
				ok = true
			}
		}
		if !ok {
			return invalid("beat status must be one of %s", strings.Join(BeatStatuses, ", "))
		}
		b.Status = s
	}
	if in.Progress != nil {
		b.Progress = strings.TrimSpace(*in.Progress)
	}
	if in.DistanceKm != nil {
		d := *in.DistanceKm
		if d < 0 || math.IsNaN(d) || math.IsInf(d, 0) {
			return invalid("distanceKm can't be negative")
		}
		b.DistanceKm = math.Round(d*100) / 100
	}
	if b.Status == "" {
		b.Status = "planned"
	}
	return nil
}

// CreateBeat adds a beat. A rep, when given, must exist; its name is copied
// onto the beat as the list shows it.
func (r *Repository) CreateBeat(in BeatInput) (models.Beat, error) {
	if in.Name == nil || strings.TrimSpace(*in.Name) == "" {
		return models.Beat{}, invalid("a beat needs a name")
	}
	var b models.Beat
	if err := applyBeat(&b, in); err != nil {
		return models.Beat{}, err
	}
	if err := r.fillBeatRep(&b); err != nil {
		return models.Beat{}, err
	}
	if r.pool != nil {
		ctx := r.bg()
		id, err := r.pgNextID(ctx, "BT")
		if err != nil {
			return models.Beat{}, err
		}
		b.ID = id
		_, err = r.pool.Exec(ctx, `
			INSERT INTO dms_beats (id, name, rep_id, rep_name, distance_km, status, progress)
			VALUES ($1,$2,$3,$4,$5,$6,$7)`,
			b.ID, b.Name, b.RepID, b.RepName, b.DistanceKm, b.Status, b.Progress)
		return b, err
	}
	r.mem.mu.Lock()
	defer r.mem.mu.Unlock()
	seq := len(r.mem.beats) + 1
	b.ID = r.mem.nextID("BT", &seq)
	r.mem.beats = append(r.mem.beats, b)
	return b, nil
}

// UpdateBeat changes only the fields given.
func (r *Repository) UpdateBeat(id string, in BeatInput) (models.Beat, error) {
	if in.empty() {
		return models.Beat{}, invalid("nothing to change")
	}
	b, err := r.GetBeat(id)
	if err != nil {
		return models.Beat{}, err
	}
	if err := applyBeat(&b, in); err != nil {
		return models.Beat{}, err
	}
	if in.RepID != nil {
		if err := r.fillBeatRep(&b); err != nil {
			return models.Beat{}, err
		}
	}
	if r.pool != nil {
		tag, err := r.pool.Exec(r.bg(), `
			UPDATE dms_beats SET name=$2, rep_id=$3, rep_name=$4, distance_km=$5, status=$6, progress=$7 WHERE id=$1`,
			id, b.Name, b.RepID, b.RepName, b.DistanceKm, b.Status, b.Progress)
		if err != nil {
			return models.Beat{}, err
		}
		if tag.RowsAffected() == 0 {
			return models.Beat{}, ErrNotFound
		}
		return b, nil
	}
	r.mem.mu.Lock()
	defer r.mem.mu.Unlock()
	for i := range r.mem.beats {
		if r.mem.beats[i].ID == id {
			r.mem.beats[i] = b
			return b, nil
		}
	}
	return models.Beat{}, ErrNotFound
}

// DeleteBeat removes a beat nobody uses. Outlets, reps and journey plans name
// beats without a foreign key, so deleting one in use would leave them
// pointing at nothing; those are refused with a count, and setting the beat
// inactive is the way to retire it.
func (r *Repository) DeleteBeat(id string) error {
	if _, err := r.GetBeat(id); err != nil {
		return err
	}
	outlets, reps, plans, err := r.beatUse(r.bg(), id)
	if err != nil {
		return err
	}
	if outlets+reps+plans > 0 {
		var parts []string
		if outlets > 0 {
			parts = append(parts, plural(outlets, "outlet"))
		}
		if reps > 0 {
			parts = append(parts, plural(reps, "field rep"))
		}
		if plans > 0 {
			parts = append(parts, plural(plans, "journey plan"))
		}
		return conflictf("beat %s is still used by %s; move them or set the beat inactive", id, strings.Join(parts, ", "))
	}
	if r.pool != nil {
		_, err := r.pool.Exec(r.bg(), `DELETE FROM dms_beats WHERE id=$1`, id)
		return err
	}
	r.mem.mu.Lock()
	defer r.mem.mu.Unlock()
	return deleteByID(&r.mem.beats, id, func(b models.Beat) string { return b.ID })
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}

func (r *Repository) beatUse(ctx context.Context, id string) (outlets, reps, plans int, err error) {
	if r.pool != nil {
		err = r.pool.QueryRow(ctx, `
			SELECT (SELECT COUNT(*) FROM dms_outlets WHERE beat_id = $1),
			       (SELECT COUNT(*) FROM dms_field_reps WHERE beat_id = $1),
			       (SELECT COUNT(*) FROM dms_journey_assignments WHERE beat_id = $1)`, id).
			Scan(&outlets, &reps, &plans)
		return
	}
	r.mem.mu.RLock()
	defer r.mem.mu.RUnlock()
	for _, o := range r.mem.outlets {
		if o.BeatID == id {
			outlets++
		}
	}
	for _, rep := range r.mem.reps {
		if rep.BeatID == id {
			reps++
		}
	}
	for _, a := range r.mem.journeyAssignments {
		if a.BeatID == id {
			plans++
		}
	}
	return
}

// fillBeatRep checks the beat's rep and copies its name ("" clears both).
func (r *Repository) fillBeatRep(b *models.Beat) error {
	if b.RepID == "" {
		b.RepName = ""
		return nil
	}
	rep, err := r.GetRep(b.RepID)
	if err != nil {
		return invalid("field rep %q not found", b.RepID)
	}
	b.RepName = rep.Name
	return nil
}
