package ghapp

import (
	"context"
	"io/fs"
	"testing/fstest"

	"airstrip/api/internal/detect"
)

// filesWorthReading are the only files whose contents are fetched: what
// detect reads (the manifest, the Procfile, and the framework config files
// the runtime decision looks at), plus the repo's own settings file
// (Client.SettingsFile).
var filesWorthReading = func() map[string]bool {
	m := map[string]bool{"package.json": true, "Procfile": true}
	for _, f := range detect.ConfigFiles() {
		m[f] = true
	}
	return m
}()

// SnapshotFor builds an in-memory fs.FS of one directory of a repo at a ref:
// every entry's name (so Stat works) plus the contents of the few files
// detect reads. Two or three API calls, no clone.
func (c *Client) SnapshotFor(ctx context.Context, installationID int64, fullName, ref, dir string) (fs.FS, error) {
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
		if filesWorthReading[e.Name] || (c.SettingsFile != "" && e.Name == c.SettingsFile) {
			if data, err := c.ReadFile(ctx, installationID, fullName, ref, e.Path); err == nil {
				f.Data = data
			}
		}
		m[e.Name] = f
	}
	return m, nil
}
