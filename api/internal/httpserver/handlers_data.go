package httpserver

// The Database and Storage tabs, and the Redis flush. Every handler here sits
// behind withApp (ownership) and checks the add-on is attached, then records
// what happened in the audit log, statement text included.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"airstrip/api/internal/auth"
	"airstrip/api/internal/awsx"
	"airstrip/api/internal/dbview"
	"airstrip/api/internal/deploy"
	"airstrip/api/internal/domain"
)

const (
	presignGetTTL = 5 * time.Minute
	presignPutTTL = 2 * time.Minute
	maxDeleteKeys = 1000
	maxQueryBytes = 64 << 10
)

// --- database ----------------------------------------------------------------

// appDatabaseURL is the app's own connection string, or a 409 when the
// guard has suspended the database (the role has no connections, so
// connecting as it would only fail).
func (s *Server) appDatabaseURL(w http.ResponseWriter, r *http.Request, app domain.App) (string, bool) {
	if app.DBState == domain.DBStateSuspended {
		writeError(w, http.StatusConflict, dbSuspendedMessage())
		return "", false
	}
	url, err := s.deploy.DatabaseURL(r.Context(), app)
	if err != nil {
		s.fail(w, err)
		return "", false
	}
	return url, true
}

func dbSuspendedMessage() string {
	return "The database is suspended. A workspace admin can bring it back with Resume on the Database tab, and it lifts on its own within 24 hours."
}

// dbTabError maps a failure to reach the app's database to a status: a
// role with no free connection (a cooldown, or the app holding all of
// them) is a 409 with a plain reason, anything else a 502.
func dbTabError(w http.ResponseWriter, app domain.App, err error) {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "too many connections for role") && app.DBState == domain.DBStateCooldown:
		writeError(w, http.StatusConflict, "The database is cooling down and its one connection is in use. Try again once the cooldown ends.")
	case strings.Contains(msg, "too many connections for role"):
		writeError(w, http.StatusConflict, "The app is using every connection its database comes with. Try again in a moment.")
	default:
		writeError(w, http.StatusBadGateway, msg)
	}
}

func (s *Server) handleDBTables(w http.ResponseWriter, r *http.Request, app domain.App) {
	url, ok := s.appDatabaseURL(w, r, app)
	if !ok {
		return
	}
	tables, err := dbview.Tables(r.Context(), url)
	if err != nil {
		dbTabError(w, app, err)
		return
	}
	writeJSON(w, http.StatusOK, tables)
}

func (s *Server) handleDBRows(w http.ResponseWriter, r *http.Request, app domain.App) {
	url, ok := s.appDatabaseURL(w, r, app)
	if !ok {
		return
	}
	q := r.URL.Query()
	schema, table := splitTable(r.PathValue("table"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	res, t, err := dbview.Rows(r.Context(), url, schema, table, limit, offset, q.Get("sort"), q.Get("dir") == "desc")
	if errors.Is(err, dbview.ErrBadIdentifier) {
		writeError(w, http.StatusNotFound, "no such table or column")
		return
	}
	if err != nil {
		dbTabError(w, app, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"table":  t,
		"result": res,
		"offset": offset,
	})
}

// splitTable accepts "schema.table" or just "table" (public).
func splitTable(v string) (string, string) {
	if i := strings.IndexByte(v, '.'); i > 0 {
		return v[:i], v[i+1:]
	}
	return "public", v
}

func (s *Server) handleDBQuery(w http.ResponseWriter, r *http.Request, app domain.App) {
	u, _ := auth.UserFrom(r.Context())
	var b struct {
		SQL   string `json:"sql"`
		Write bool   `json:"write"`
	}
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(b.SQL) > maxQueryBytes {
		writeError(w, http.StatusBadRequest, "that statement is too long")
		return
	}
	url, ok := s.appDatabaseURL(w, r, app)
	if !ok {
		return
	}
	res, qerr := dbview.Query(r.Context(), url, b.SQL, b.Write)
	// The statement text is kept for store.AuditSQLRetention and then
	// redacted (it can carry customer data in its literals). The hash stays,
	// so a statement can still be matched against a later report.
	sum := sha256.Sum256([]byte(b.SQL))
	detail := map[string]any{"sql": truncate(b.SQL, 2000), "sqlSha256": hex.EncodeToString(sum[:]), "write": b.Write}
	if qerr != nil {
		detail["error"] = qerr.Error()
	} else {
		detail["command"] = res.Command
		detail["rows"] = res.RowCount
	}
	action := "db.query"
	if b.Write {
		action = "db.write"
	}
	s.deploy.Audit(r.Context(), u, action, &app, detail)
	if qerr != nil {
		if strings.Contains(qerr.Error(), "too many connections for role") {
			dbTabError(w, app, qerr)
			return
		}
		writeError(w, http.StatusBadRequest, qerr.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// --- storage -----------------------------------------------------------------

type objectJSON struct {
	Key          string    `json:"key"`
	Size         int64     `json:"size"`
	LastModified time.Time `json:"lastModified"`
	ETag         string    `json:"etag"`
	ContentType  string    `json:"contentType,omitempty"`
}

func toObject(o awsx.ObjectInfo) objectJSON {
	return objectJSON{Key: o.Key, Size: o.Size, LastModified: o.LastModified, ETag: o.ETag, ContentType: o.ContentType}
}

func (s *Server) objects(w http.ResponseWriter, app domain.App) (string, awsx.Objects, bool) {
	bucket, err := s.deploy.Bucket(app)
	if err != nil {
		s.fail(w, err)
		return "", nil, false
	}
	return bucket, s.deploy.Objects(), true
}

// cleanKey rejects keys that could escape the browser's idea of a path.
func cleanKey(k string) (string, bool) {
	if k == "" || len(k) > 1024 || strings.HasPrefix(k, "/") || strings.Contains(k, "//") || strings.Contains(k, "..") {
		return "", false
	}
	for _, r := range k {
		if r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	return k, true
}

func (s *Server) handleStorageList(w http.ResponseWriter, r *http.Request, app domain.App) {
	bucket, objs, ok := s.objects(w, app)
	if !ok {
		return
	}
	q := r.URL.Query()
	prefix := strings.TrimPrefix(q.Get("prefix"), "/")
	if prefix != "" {
		if _, ok := cleanKey(prefix); !ok {
			writeError(w, http.StatusBadRequest, "bad prefix")
			return
		}
		if !strings.HasSuffix(prefix, "/") {
			prefix += "/"
		}
	}
	page, err := objs.List(r.Context(), bucket, prefix, q.Get("token"), 200)
	if errors.Is(err, awsx.ErrNotFound) {
		writeError(w, http.StatusConflict, "the bucket does not exist yet; it is created by the next deployment")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	out := make([]objectJSON, 0, len(page.Objects))
	for _, o := range page.Objects {
		out = append(out, toObject(o))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"bucket":    bucket,
		"prefix":    prefix,
		"prefixes":  page.Prefixes,
		"objects":   out,
		"nextToken": page.NextToken,
	})
}

func (s *Server) handleStorageHead(w http.ResponseWriter, r *http.Request, app domain.App) {
	bucket, objs, ok := s.objects(w, app)
	if !ok {
		return
	}
	key, ok := cleanKey(r.URL.Query().Get("key"))
	if !ok {
		writeError(w, http.StatusBadRequest, "bad key")
		return
	}
	info, err := objs.Head(r.Context(), bucket, key)
	if errors.Is(err, awsx.ErrNotFound) {
		writeError(w, http.StatusNotFound, "no such object")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, toObject(info))
}

func (s *Server) handleStoragePresign(w http.ResponseWriter, r *http.Request, app domain.App) {
	u, _ := auth.UserFrom(r.Context())
	bucket, objs, ok := s.objects(w, app)
	if !ok {
		return
	}
	var b struct {
		Key         string `json:"key"`
		Method      string `json:"method"`
		ContentType string `json:"contentType"`
		Size        int64  `json:"size"`
	}
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	key, ok := cleanKey(b.Key)
	if !ok || strings.HasSuffix(key, "/") {
		writeError(w, http.StatusBadRequest, "bad key")
		return
	}
	var (
		url string
		ttl time.Duration
		err error
	)
	switch strings.ToUpper(b.Method) {
	case "GET":
		ttl = presignGetTTL
		url, err = objs.PresignGet(r.Context(), bucket, key, ttl, path.Base(key))
		s.deploy.Audit(r.Context(), u, "storage.download", &app, map[string]any{"key": key})
	case "PUT":
		ttl = presignPutTTL
		url, err = objs.PresignPut(r.Context(), bucket, key, b.ContentType, ttl)
		s.deploy.Audit(r.Context(), u, "storage.upload", &app, map[string]any{"key": key, "size": b.Size, "contentType": b.ContentType})
	default:
		writeError(w, http.StatusBadRequest, "method must be GET or PUT")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"url":       url,
		"method":    strings.ToUpper(b.Method),
		"expiresAt": time.Now().Add(ttl).UTC(),
	})
}

func (s *Server) handleStorageFolder(w http.ResponseWriter, r *http.Request, app domain.App) {
	u, _ := auth.UserFrom(r.Context())
	bucket, objs, ok := s.objects(w, app)
	if !ok {
		return
	}
	var b struct {
		Prefix string `json:"prefix"`
	}
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	prefix := strings.TrimSuffix(strings.TrimPrefix(b.Prefix, "/"), "/") + "/"
	if _, ok := cleanKey(prefix); !ok || prefix == "/" {
		writeError(w, http.StatusBadRequest, "bad folder name")
		return
	}
	if err := objs.PutEmpty(r.Context(), bucket, prefix); err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	s.deploy.Audit(r.Context(), u, "storage.folder", &app, map[string]any{"prefix": prefix})
	writeJSON(w, http.StatusCreated, map[string]string{"prefix": prefix})
}

func (s *Server) handleStorageDelete(w http.ResponseWriter, r *http.Request, app domain.App) {
	u, _ := auth.UserFrom(r.Context())
	bucket, objs, ok := s.objects(w, app)
	if !ok {
		return
	}
	var b struct {
		Keys []string `json:"keys"`
	}
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(b.Keys) == 0 || len(b.Keys) > maxDeleteKeys {
		writeError(w, http.StatusBadRequest, "give between 1 and 1000 keys")
		return
	}
	keys := make([]string, 0, len(b.Keys))
	for _, k := range b.Keys {
		ck, ok := cleanKey(k)
		if !ok {
			writeError(w, http.StatusBadRequest, "bad key: "+k)
			return
		}
		keys = append(keys, ck)
	}
	// A "folder" key deletes everything under it, like the console does.
	expanded := []string{}
	for _, k := range keys {
		if !strings.HasSuffix(k, "/") {
			expanded = append(expanded, k)
			continue
		}
		token := ""
		for {
			page, err := objs.List(r.Context(), bucket, k, token, 1000)
			if err != nil {
				writeError(w, http.StatusBadGateway, err.Error())
				return
			}
			expanded = append(expanded, k)
			for _, o := range page.Objects {
				expanded = append(expanded, o.Key)
			}
			for _, p := range page.Prefixes {
				// Nested folders: one more level per pass is enough for the
				// console's use; deeper trees come back through the list.
				sub, err := objs.List(r.Context(), bucket, p, "", 1000)
				if err == nil {
					expanded = append(expanded, p)
					for _, o := range sub.Objects {
						expanded = append(expanded, o.Key)
					}
				}
			}
			if page.NextToken == "" {
				break
			}
			token = page.NextToken
		}
	}
	n, err := objs.Delete(r.Context(), bucket, expanded)
	sample := keys
	if len(sample) > 20 {
		sample = sample[:20]
	}
	s.deploy.Audit(r.Context(), u, "storage.delete", &app, map[string]any{"count": n, "keys": sample})
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"deleted": n})
}

// --- redis -------------------------------------------------------------------

func (s *Server) handleCacheFlush(w http.ResponseWriter, r *http.Request, app domain.App) {
	u, _ := auth.UserFrom(r.Context())
	d, err := s.deploy.FlushCache(r.Context(), u, app)
	if err != nil {
		if errors.Is(err, deploy.ErrNotAttached) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, s.toDeployment(d))
}
