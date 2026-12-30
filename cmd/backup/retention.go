package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3"
)

const retention = 30 * 24 * time.Hour

// Keep the last point BEFORE the boundary too. A deletion between two
// successful backups must remain recoverable for 30 days after it was observed.
func protectedPoints(ids []string, now time.Time) (map[string]bool, error) {
	keep := map[string]bool{}
	months := map[string]bool{}
	before := false
	bangkok := time.FixedZone("Asia/Bangkok", 7*60*60)
	for _, id := range slices.Backward(ids) {
		fields := pointName.FindStringSubmatch(id)
		if fields == nil {
			return nil, errors.New("bad point name")
		}
		created, err := time.Parse(pointTime, fields[1])
		if err != nil {
			return nil, err
		}
		month := created.In(bangkok).Format("2006-01")
		if !months[month] && len(months) < 12 {
			months[month] = true
			keep[id] = true
		}
		if !created.Before(now.Add(-retention)) {
			keep[id] = true
		} else if !before {
			before = true
			keep[id] = true
		}
	}
	return keep, nil
}

func (r repository) points(ctx context.Context) ([]string, error) {
	b := r.bucket
	b.prefix += "points/"
	objects, err := b.inventory(ctx, false)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, o := range objects {
		id := strings.TrimPrefix(o.Key, b.prefix)
		if !pointName.MatchString(id) {
			return nil, errors.New("unexpected restore point entry")
		}
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids, nil
}

// Only clean this application's versioned backup prefix. Inspect every retained
// reference first and delete expired point markers before unused payloads.
func (r repository) prune(ctx context.Context, now time.Time, apply bool) error {
	ids, err := r.points(ctx)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return errors.New("no published backups, refusing cleanup")
	}
	keep, err := protectedPoints(ids, now)
	if err != nil {
		return err
	}
	live := map[string]bool{}
	var remove []string
	for _, id := range ids {
		idx, err := r.readIndex(ctx, id)
		if err != nil {
			return err
		}
		if !keep[id] {
			remove = append(remove, "points/"+id)
			continue
		}
		for _, name := range idx.DB {
			live[name] = true
		}
		for _, name := range idx.Files {
			live[name] = true
		}
	}
	objects, err := r.bucket.inventory(ctx, false)
	if err != nil {
		return err
	}
	for _, o := range objects {
		name := strings.TrimPrefix(o.Key, r.prefix)
		if live[name] && o.Size > 0 {
			delete(live, name)
			continue
		}
		if (blobName.MatchString(name) || partName.MatchString(name)) && !o.Modified.IsZero() && o.Modified.Before(now.Add(-retention)) {
			remove = append(remove, name)
		}
	}
	if len(live) > 0 {
		return errors.New("retained backup is incomplete, refusing cleanup")
	}
	fmt.Printf("Retention: points kept=%d entries eligible=%d apply=%v\n", len(keep), len(remove), apply)
	if !apply || len(remove) == 0 {
		return nil
	}
	latest, err := r.points(ctx)
	if err != nil {
		return err
	}
	if !slices.Equal(ids, latest) {
		return errors.New("backup list changed, refusing cleanup")
	}
	for _, name := range remove {
		k := r.prefix + name
		if _, err := r.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &r.name, Key: &k}); err != nil {
			return r2Error("remove expired backup entry", err)
		}
	}
	return nil
}
