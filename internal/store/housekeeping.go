package store

import "context"

// The images that must survive pruning: for every app, the images of its last
// perApp successful deploys (the current one is always among them), plus the
// images of deploys still running, which may have been pulled moments ago.
func (s *Store) ImagesToKeep(ctx context.Context, perApp int) (map[string]bool, error) {
	live, err := s.q.ListLiveImages(ctx, string(StatusSucceeded))
	if err != nil {
		return nil, err
	}
	keep := map[string]bool{}
	seen := map[int64]map[string]bool{}
	for _, r := range live {
		if seen[r.AppID] == nil {
			seen[r.AppID] = map[string]bool{}
		}
		if len(seen[r.AppID]) < perApp {
			seen[r.AppID][r.ImageID] = true
			keep[r.ImageID] = true
		}
	}
	inFlight, err := s.q.ListImagesInFlight(ctx, string(StatusRunning))
	if err != nil {
		return nil, err
	}
	for _, id := range inFlight {
		keep[id] = true
	}
	return keep, nil
}

// Every image ID a deploy ever recorded: the only images daemontty may prune.
func (s *Store) RecordedImages(ctx context.Context) ([]string, error) {
	return s.q.ListRecordedImages(ctx)
}

func (s *Store) CurrentContainers(ctx context.Context) (map[string]bool, error) {
	ids, err := s.q.ListCurrentContainers(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}
