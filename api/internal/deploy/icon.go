package deploy

import (
	"context"
	"io/fs"
	"path"
	"strings"

	"airstrip/api/internal/domain"
)

// iconCandidates are where web projects keep a favicon, most specific first.
// Only paths whose top-level folder exists in the snapshot are fetched, so a
// typical repo costs one or two extra API calls per build.
var iconCandidates = []string{
	"public/favicon.svg", "public/favicon.ico", "public/favicon.png", "public/icon.svg", "public/icon.png",
	"src/app/icon.png", "src/app/icon.svg", "src/app/favicon.ico", "app/icon.png", "app/icon.svg", "app/favicon.ico",
	"static/favicon.svg", "static/favicon.ico", "static/favicon.png",
	"favicon.svg", "favicon.ico", "favicon.png",
}

const maxIconBytes = 256 << 10

var iconTypes = map[string]string{".svg": "image/svg+xml", ".ico": "image/x-icon", ".png": "image/png"}

// refreshIcon takes the repository's favicon at the deployed commit and
// stores it on the app; a repo that has none clears any earlier icon.
func (s *Service) refreshIcon(ctx context.Context, app domain.App, sha string, fsys fs.FS) {
	for _, cand := range iconCandidates {
		if top, _, nested := strings.Cut(cand, "/"); nested {
			if _, err := fs.Stat(fsys, top); err != nil {
				continue
			}
		} else if _, err := fs.Stat(fsys, cand); err != nil {
			continue
		}
		full := cand
		if app.RootDir != "" {
			full = path.Join(app.RootDir, cand)
		}
		data, err := s.gh.ReadFile(ctx, app.InstallationID, app.RepoFullName, sha, full)
		if err != nil || len(data) == 0 || len(data) > maxIconBytes {
			continue
		}
		if err := s.store.SetAppIcon(ctx, app.ID, data, iconTypes[path.Ext(cand)]); err != nil {
			s.log.Warn("store app icon", "app", app.Name, "err", err)
		}
		return
	}
	if app.IconType != "" {
		if err := s.store.SetAppIcon(ctx, app.ID, nil, ""); err != nil {
			s.log.Warn("clear app icon", "app", app.Name, "err", err)
		}
	}
}
