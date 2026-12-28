package deploy

import (
	"context"
	"errors"

	"github.com/alperb/daemontty/internal/runtime"
)

// Removes containers labelled as daemontty's that are not any app's current
// container: leftovers of a crash mid-deploy or of a failed app delete. Only
// safe while no deploy can be in flight (at startup, before serving), since a
// container being deployed is not anyone's current container yet.
func (d *Deployer) SweepOrphans(ctx context.Context) (int, error) {
	current, err := d.Store.CurrentContainers(ctx)
	if err != nil {
		return 0, err
	}
	managed, err := d.RT.ListManaged(ctx)
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, c := range managed {
		if current[c.ID] {
			continue
		}
		if err := d.RT.Remove(ctx, c.ID); err != nil {
			d.Log.Warn("remove orphaned container", "container", shortID(c.ID), "app", c.Labels[runtime.LabelApp], "err", err)
			continue
		}
		d.Log.Info("removed orphaned container", "container", shortID(c.ID), "app", c.Labels[runtime.LabelApp], "deploy", c.Labels[runtime.LabelDeploy])
		removed++
	}
	return removed, nil
}

// Removes images that daemontty pulled and no longer needs (ADR 0031). Images
// it never recorded are not touched, and Docker refuses to remove an image a
// container still uses.
func (d *Deployer) PruneImages(ctx context.Context) (int, error) {
	if d.CountImagesKept <= 0 {
		return 0, nil
	}
	d.imageMu.Lock()
	defer d.imageMu.Unlock()
	keep, err := d.Store.ImagesToKeep(ctx, d.CountImagesKept)
	if err != nil {
		return 0, err
	}
	recorded, err := d.Store.RecordedImages(ctx)
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, id := range recorded {
		if keep[id] {
			continue
		}
		if _, err := d.RT.ImageID(ctx, id); errors.Is(err, runtime.ErrImageNotFound) {
			continue
		}
		switch err := d.RT.RemoveImage(ctx, id); {
		case err == nil:
			d.Log.Info("pruned image", "image", shortImageID(id))
			removed++
		case errors.Is(err, runtime.ErrImageInUse):
		default:
			d.Log.Warn("prune image", "image", shortImageID(id), "err", err)
		}
	}
	return removed, nil
}

func (d *Deployer) pruneInBackground() {
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), DURATION_PRUNE)
		defer cancel()
		if _, err := d.PruneImages(ctx); err != nil {
			d.Log.Warn("prune images", "err", err)
		}
	}()
}
