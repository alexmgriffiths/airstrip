package ghapp

import (
	"context"
	"io/fs"
	"testing/fstest"
)

// filesWorthReading are the only files whose contents are fetched: what
// detect reads, plus the repo's own Runway settings.
var filesWorthReading = map[string]bool{
	"package.json": true,
	"Procfile":     true,
	"runway.json":  true,
}

// SnapshotFS builds an in-memory fs.FS of one directory of a repo at a ref:
// every entry's name (so Stat works) plus the contents of the few files
// detect reads. Two or three API calls, no clone.
func (c *Client) SnapshotFS(ctx context.Context, installationID int64, fullName, ref, dir string) (fs.FS, error) {
	entries, err := c.ListDir(ctx, installationID, fullName, ref, dir)
	if err != nil {
		return nil, err
	}
	m := fstest.MapFS{}
	for _, e := range entries {
		if e.Type == "dir" {
			m[e.Name] = &fstest.MapFile{Mode: fs.ModeDir}
			continue
		}
		f := &fstest.MapFile{}
		if filesWorthReading[e.Name] {
			if data, err := c.ReadFile(ctx, installationID, fullName, ref, e.Path); err == nil {
				f.Data = data
			}
		}
		m[e.Name] = f
	}
	return m, nil
}
