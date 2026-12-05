package bektoswp

import (
	"context"
	"io/fs"
	"time"
)

type Options struct {
	NVDBase     string
	NVDKey      string
	Delay       time.Duration
	Advisories  fs.FS  // nil = embedded advisories
	AdvisoryDir string // directory inside Advisories
	SkipNVD     bool   // community advisories only (offline)
	Log         func(string)
}

// Build assembles the feed from NVD and the community advisories.
func Build(ctx context.Context, o Options) (Feed, error) {
	feed := Feed{}
	if !o.SkipNVD {
		base := o.NVDBase
		if base == "" {
			base = DefaultNVDBase
		}
		delay := o.Delay
		if delay == 0 {
			delay = 7 * time.Second
			if o.NVDKey != "" {
				delay = 700 * time.Millisecond
			}
		}
		nvd := &NVD{Base: base, APIKey: o.NVDKey, Delay: delay, Log: o.Log}
		f, err := nvd.Fetch(ctx)
		if err != nil {
			return nil, err
		}
		feed = f
	}
	fsys, dir := o.Advisories, o.AdvisoryDir
	if fsys == nil {
		fsys, dir = embeddedAdvisories, "advisories"
	}
	ads, err := LoadAdvisories(fsys, dir)
	if err != nil {
		return nil, err
	}
	for _, a := range ads {
		feed[a.ID] = a.record()
	}
	return feed, nil
}
