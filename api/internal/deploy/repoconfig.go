package deploy

import (
	"context"
	"fmt"
	"strings"

	"airstrip/api/internal/domain"
	"airstrip/api/internal/repoconfig"
)

// applyRepoConfig reads the repo's settings file ({platform}.json) at the commit being deployed and makes
// the app match it: the file owns every key it mentions, on every build, so
// people change settings by editing the file. Keys the file leaves out stay
// as Settings has them. Destructive changes (removing a database or storage)
// are never taken from the file. Rollbacks reuse an old commit and do not
// re-apply its config. Everything applied is one audit row.
func (s *Service) applyRepoConfig(ctx context.Context, app domain.App, d domain.Deployment) (domain.App, string, error) {
	if d.Trigger == domain.TriggerRollback || d.CommitSHA == "" || !s.gh.Configured() {
		return app, "", nil
	}
	fsys, err := s.gh.SnapshotFor(ctx, app.InstallationID, app.RepoFullName, d.CommitSHA, app.RootDir)
	if err != nil {
		return app, "", err
	}
	s.refreshIcon(ctx, app, d.CommitSHA, fsys)
	cfg, err := repoconfig.Load(fsys, s.cfg.RepoConfigFile())
	if err != nil {
		s.audit(ctx, domain.User{}, "config.apply", &app, map[string]any{"commit": d.CommitSHA, "error": err.Error()})
		return app, "", err
	}
	// The runtime is re-checked at every commit (docs/adr/0001 section 3):
	// a repository that now needs a server moves to a container and says
	// so on this deployment; the reverse is only offered.
	app, note, err := s.applyDetectedRuntime(ctx, app, d, fsys, cfg != nil && cfg.Runtime != nil)
	if err != nil {
		return app, "", err
	}
	if cfg == nil {
		if len(app.ConfigManaged) > 0 {
			// The file is gone: stop claiming its keys, keep the values.
			if err := s.store.SetAppConfigManaged(ctx, app.ID, nil); err != nil {
				return app, note, err
			}
			app.ConfigManaged = nil
		}
		return app, note, nil
	}

	orig := app
	var changed, managed []string
	warnings := append([]string(nil), cfg.Warnings...)
	own := func(key string) { managed = append(managed, key) }
	set := func(key string, changedNow bool) {
		own(key)
		if changedNow {
			changed = append(changed, key)
		}
	}

	if cfg.Kind != nil && domain.AppKind(*cfg.Kind) != app.Kind {
		warnings = append(warnings, fmt.Sprintf("kind cannot change after creation (app is %s)", app.Kind))
	}
	if cfg.Builder != nil {
		set("builder", string(app.Builder) != *cfg.Builder)
		app.Builder = domain.Builder(*cfg.Builder)
	}
	if cfg.BuildCommand != nil {
		set("buildCommand", app.BuildCommand != *cfg.BuildCommand)
		app.BuildCommand = *cfg.BuildCommand
	}
	if cfg.OutputDir != nil {
		set("outputDir", app.OutputDir != *cfg.OutputDir)
		app.OutputDir = *cfg.OutputDir
	}
	if cfg.StartCommand != nil {
		set("startCommand", app.StartCommand != *cfg.StartCommand)
		app.StartCommand = *cfg.StartCommand
	}
	if app.Kind == domain.AppKindWeb {
		if cfg.Port != nil {
			set("port", app.Port != *cfg.Port)
			app.Port = *cfg.Port
		}
		if cfg.HealthPath != nil {
			set("healthPath", app.HealthPath != *cfg.HealthPath)
			app.HealthPath = *cfg.HealthPath
		}
		if cfg.Replicas != nil {
			set("replicas", app.Replicas != *cfg.Replicas)
			app.Replicas = *cfg.Replicas
		}
		if cfg.RequireSignIn != nil {
			switch {
			case !s.signInGatingOn(ctx):
				warnings = append(warnings, "requireSignIn: sign-in in front of apps is not available")
			case *cfg.RequireSignIn && !s.AuthGatingAvailable():
				warnings = append(warnings, "requireSignIn: sign-in gating is not available on this control plane")
			case !*cfg.RequireSignIn && app.RequireAuth:
				// The file can turn sign-in on, never off: making an app
				// public is an admin's decision, taken in Settings.
				warnings = append(warnings, "requireSignIn: false ignored; making an app public is an admin action (Settings → Sign-in)")
			default:
				set("requireSignIn", app.RequireAuth != *cfg.RequireSignIn)
				app.RequireAuth = *cfg.RequireSignIn
			}
		}
	}
	if cfg.CPU != nil {
		set("cpu", app.CPU != *cfg.CPU)
		app.CPU = *cfg.CPU
	}
	if cfg.MemoryMB != nil {
		set("memoryMb", app.MemoryMB != *cfg.MemoryMB)
		app.MemoryMB = *cfg.MemoryMB
	}
	if cfg.Runtime != nil {
		want := domain.Runtime(*cfg.Runtime).OrDefault()
		probe := app
		probe.Runtime = want
		if want == domain.RuntimeStatic {
			probe.StaticMode = detectedStaticMode(app)
		}
		applyDefaults(&probe)
		if err := s.validateRuntime(probe); err != nil {
			warnings = append(warnings, "runtime: "+err.Error())
		} else {
			own("runtime")
			if want != app.Runtime.OrDefault() {
				changed = append(changed, "runtime")
				app.Runtime, app.StaticMode = probe.Runtime, probe.StaticMode
				note = joinNote(note, "Now runs as "+strings.ToLower(want.Label())+" ("+s.cfg.RepoConfigFile()+")")
				_ = s.store.SetRuntimeNotice(ctx, app.ID, "")
				defer func() {
					if err := s.SyncTenant(context.Background(), app); err != nil {
						s.log.Warn("tenant after runtime change from file", "app", app.Name, "err", err)
					}
				}()
			}
		}
	}
	applyDefaults(&app)
	if err := validateApp(app); err != nil {
		// Most often an impossible cpu/memory pairing. Keep the previous
		// size, apply everything else, and say so.
		warnings = append(warnings, "size not applied: "+err.Error())
		app.CPU, app.MemoryMB, app.Replicas = orig.CPU, orig.MemoryMB, orig.Replicas
		changed, managed = without(changed, "cpu", "memoryMb", "replicas"), without(managed, "cpu", "memoryMb", "replicas")
		if err := validateApp(app); err != nil {
			return orig, note, fmt.Errorf("%s produced invalid settings: %w", s.cfg.RepoConfigFile(), err)
		}
	}
	if len(changed) > 0 {
		if err := s.store.UpdateAppSettings(ctx, app); err != nil {
			return app, note, err
		}
	}
	if app.RequireAuth && contains(changed, "requireSignIn") {
		if err := s.syncAuthClient(ctx); err != nil {
			warnings = append(warnings, "sign-in callback could not be registered: "+err.Error())
		}
	}

	// Add-ons: the file can add, and can turn Redis off, but never removes
	// data. Someone has to do that in Settings on purpose.
	if cfg.Database != nil {
		own("database")
		if *cfg.Database && !app.Runtime.HasServer() {
			warnings = append(warnings, "database: a static site runs nothing to hand a database to")
		} else if *cfg.Database && !app.HasDatabase {
			if _, err := s.ProvisionDatabase(ctx, domain.User{}, app); err != nil {
				warnings = append(warnings, "database: "+err.Error())
			} else {
				app.HasDatabase = true
				changed = append(changed, "database")
			}
		} else if !*cfg.Database && app.HasDatabase {
			warnings = append(warnings, "database: false ignored; remove the database from Settings if you mean it")
		}
	}
	if cfg.Redis != nil {
		own("redis")
		if *cfg.Redis && app.Runtime.OrDefault() != domain.RuntimeContainer {
			warnings = append(warnings, "redis: "+ErrRedisNeedsContainer.Error())
		} else if *cfg.Redis != app.HasCache {
			if err := s.store.SetAppHasCache(ctx, app.ID, *cfg.Redis); err != nil {
				return app, note, err
			}
			app.HasCache = *cfg.Redis
			changed = append(changed, "redis")
		}
	}
	if cfg.StorageWanted && cfg.StorageDays != nil {
		own("storage")
		if !app.HasStorage || app.StorageRetentionDays != *cfg.StorageDays {
			if err := s.store.SetAppStorage(ctx, app.ID, true, *cfg.StorageDays); err != nil {
				return app, note, err
			}
			app.HasStorage, app.StorageRetentionDays = true, *cfg.StorageDays
			changed = append(changed, "storage")
		}
	}

	// Schedules.
	if cs, err := s.cronStore(); err == nil {
		if app.Kind == domain.AppKindJob && (cfg.Schedule != nil || cfg.TimeoutMinutes != nil) {
			own("schedule")
			in := JobInput{}
			if cfg.Schedule != nil {
				in.Schedule = *cfg.Schedule
			}
			if cfg.TimeoutMinutes != nil {
				in.TimeoutMinutes = *cfg.TimeoutMinutes
			}
			run, err := cs.GetCronJob(ctx, app.ID, domain.JobAppRunName)
			if err == nil {
				before := run
				if err := applyJobInput(&run, in); err != nil {
					warnings = append(warnings, "schedule: "+err.Error())
				} else if run.ScheduleExpr != before.ScheduleExpr || run.TimeoutMinutes != before.TimeoutMinutes {
					if err := cs.UpdateCronJob(ctx, run); err != nil {
						return app, note, err
					}
					changed = append(changed, "schedule")
				}
			}
		}
		if app.Kind == domain.AppKindWeb && cfg.Jobs != nil {
			// The file owns the whole list: create, update, and remove what it no longer names.
			own("jobs")
			existing, err := cs.ListCronJobs(ctx, app.ID)
			if err != nil {
				return app, note, err
			}
			byName := map[string]domain.CronJob{}
			for _, j := range existing {
				byName[j.Name] = j
			}
			for _, want := range cfg.Jobs {
				in := JobInput{Schedule: want.Schedule, Command: want.Command, TimeoutMinutes: want.TimeoutMinutes}
				if cur, ok := byName[want.Name]; ok {
					before := cur
					if err := applyJobInput(&cur, in); err != nil {
						warnings = append(warnings, "job "+want.Name+": "+err.Error())
						continue
					}
					if cur.ScheduleExpr != before.ScheduleExpr || cur.Command != before.Command || cur.TimeoutMinutes != before.TimeoutMinutes {
						if err := cs.UpdateCronJob(ctx, cur); err != nil {
							return app, note, err
						}
						changed = append(changed, "job "+want.Name)
					}
					delete(byName, want.Name)
					continue
				}
				if !jobNameRe.MatchString(want.Name) {
					warnings = append(warnings, "job "+want.Name+": bad name")
					continue
				}
				job := domain.CronJob{AppID: app.ID, Name: want.Name, TimeoutMinutes: defaultJobTimeout, Enabled: true, CreatedBy: s.cfg.RepoConfigFile()}
				if err := applyJobInput(&job, in); err != nil {
					warnings = append(warnings, "job "+want.Name+": "+err.Error())
					continue
				}
				if err := cs.CreateCronJob(ctx, &job); err != nil {
					return app, note, err
				}
				changed = append(changed, "job "+want.Name)
			}
			for name := range byName {
				if err := cs.DeleteCronJob(ctx, app.ID, name); err != nil {
					return app, note, err
				}
				changed = append(changed, "removed job "+name)
			}
		}
	}

	if err := s.store.SetAppConfigManaged(ctx, app.ID, managed); err != nil {
		return app, note, err
	}
	app.ConfigManaged = managed
	if len(changed) > 0 || len(warnings) > 0 {
		s.audit(ctx, domain.User{}, "config.apply", &app, map[string]any{
			"commit": d.CommitSHA, "changed": strings.Join(changed, ", "), "warnings": strings.Join(warnings, "; "),
		})
	}
	updated, err := s.store.GetAppByID(ctx, app.ID)
	return updated, note, err
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func without(list []string, drop ...string) []string {
	out := make([]string, 0, len(list))
	for _, x := range list {
		if !contains(drop, x) {
			out = append(out, x)
		}
	}
	return out
}
