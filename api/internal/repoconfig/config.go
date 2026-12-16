// Package repoconfig reads a repository's {platform}.json (airstrip.json by
// default; the name follows PLATFORM_NAME): settings the wizard
// fills in when the app is created, so a repo can carry its own deploy
// configuration the way a railway.json does. Everything is optional; the
// file only pre-fills the wizard, and the person creating the app can still
// change any of it. Unknown keys and bad values are reported as warnings
// rather than rejecting the file, so a typo costs one field, not the flow.
package repoconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"airstrip/api/internal/schedule"
)

// FileName is the settings file looked up in the app's root folder:
// {platform}.json (config.Config.RepoConfigFile).
func FileName(platform string) string { return platform + ".json" }

// Config is what the file can set. Pointers mean "not mentioned".
type Config struct {
	Kind *string `json:"kind,omitempty"` // web | job

	Builder      *string `json:"builder,omitempty"` // buildpacks | dockerfile | static
	BuildCommand *string `json:"buildCommand,omitempty"`
	OutputDir    *string `json:"outputDir,omitempty"`
	StartCommand *string `json:"startCommand,omitempty"`
	Port         *int    `json:"port,omitempty"`
	HealthPath   *string `json:"healthPath,omitempty"`

	CPU           *int  `json:"cpu,omitempty"`
	MemoryMB      *int  `json:"memoryMb,omitempty"`
	Replicas      *int  `json:"replicas,omitempty"`
	RequireSignIn *bool `json:"requireSignIn,omitempty"`
	// Runtime overrides the detected deployment model: static | serverless | container.
	Runtime *string `json:"runtime,omitempty"`

	Database      *bool `json:"database,omitempty"`
	Redis         *bool `json:"redis,omitempty"`
	StorageDays   *int  `json:"storageRetentionDays,omitempty"` // 0 = keep forever; absent = no storage
	StorageWanted bool  `json:"storage,omitempty"`

	Schedule       *string `json:"schedule,omitempty"` // job apps: when the start command runs
	TimeoutMinutes *int    `json:"timeoutMinutes,omitempty"`

	Jobs []Job `json:"jobs,omitempty"` // extra jobs on a web app

	// Applied lists, in plain words, what the file set. Warnings lists what
	// it tried to set and could not.
	Applied  []string `json:"applied"`
	Warnings []string `json:"warnings"`
}

// Job is one entry under "jobs".
type Job struct {
	Name           string `json:"name"`
	Schedule       string `json:"schedule"`
	Command        string `json:"command"`
	TimeoutMinutes int    `json:"timeoutMinutes,omitempty"`
}

// The file mirrors railway.json's shape: a "build" group, a "deploy" group,
// and the platform's own "addons", "schedule" and "jobs".
type file struct {
	Schema string `json:"$schema"`
	Kind   string `json:"kind"`
	Build  struct {
		Builder      *string `json:"builder"`
		BuildCommand *string `json:"buildCommand"`
		OutputDir    *string `json:"outputDir"`
	} `json:"build"`
	Deploy struct {
		StartCommand  *string `json:"startCommand"`
		Port          *int    `json:"port"`
		HealthPath    *string `json:"healthPath"`
		CPU           *int    `json:"cpu"`
		MemoryMB      *int    `json:"memoryMb"`
		Replicas      *int    `json:"replicas"`
		RequireSignIn *bool   `json:"requireSignIn"`
		Runtime       *string `json:"runtime"`
	} `json:"deploy"`
	Addons struct {
		Database *bool           `json:"database"`
		Redis    *bool           `json:"redis"`
		Storage  json.RawMessage `json:"storage"` // true, or {"retentionDays": 90}
	} `json:"addons"`
	Schedule struct {
		Runs           *string `json:"runs"`
		TimeoutMinutes *int    `json:"timeoutMinutes"`
	} `json:"schedule"`
	Jobs []struct {
		Name           string  `json:"name"`
		Runs           string  `json:"runs"`
		Command        string  `json:"command"`
		TimeoutMinutes int     `json:"timeoutMinutes"`
		Schedule       *string `json:"schedule"` // accepted as an alias of "runs"
	} `json:"jobs"`
}

var knownKeys = map[string][]string{
	"":         {"$schema", "kind", "build", "deploy", "addons", "schedule", "jobs"},
	"build":    {"builder", "buildCommand", "outputDir"},
	"deploy":   {"startCommand", "port", "healthPath", "cpu", "memoryMb", "replicas", "requireSignIn", "runtime"},
	"addons":   {"database", "redis", "storage"},
	"schedule": {"runs", "timeoutMinutes"},
}

// Load reads the settings file (name, see FileName) from the root of fsys. It returns nil, nil when the
// file is absent, and a Config with Warnings (never an error) when it is
// present but partly wrong. Only a file that is not JSON at all is an error.
func Load(fsys fs.FS, name string) (*Config, error) {
	raw, err := fs.ReadFile(fsys, name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return Parse(raw)
}

// Parse is Load without the file system.
func Parse(raw []byte) (*Config, error) {
	var f file
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("the settings file is not valid JSON: %w", err)
	}
	c := &Config{Applied: []string{}, Warnings: []string{}}
	c.Warnings = append(c.Warnings, unknownKeys(raw)...)

	warn := func(format string, a ...any) { c.Warnings = append(c.Warnings, fmt.Sprintf(format, a...)) }
	did := func(format string, a ...any) { c.Applied = append(c.Applied, fmt.Sprintf(format, a...)) }

	switch f.Kind {
	case "":
	case "web", "job":
		c.Kind = &f.Kind
		did("kind: %s", f.Kind)
	default:
		warn("kind %q is not web or job", f.Kind)
	}
	if b := f.Build.Builder; b != nil {
		switch *b {
		case "buildpacks", "dockerfile", "static":
			c.Builder = b
			did("builder: %s", *b)
		default:
			warn("build.builder %q is not buildpacks, dockerfile or static", *b)
		}
	}
	if v := f.Build.BuildCommand; v != nil {
		c.BuildCommand = v
		did("build command")
	}
	if v := f.Build.OutputDir; v != nil {
		c.OutputDir = v
		did("output folder: %s", *v)
	}
	if v := f.Deploy.StartCommand; v != nil {
		c.StartCommand = v
		did("start command")
	}
	if v := f.Deploy.Port; v != nil {
		if *v < 1024 || *v > 65535 {
			warn("deploy.port %d is outside 1024-65535", *v)
		} else {
			c.Port = v
			did("port: %d", *v)
		}
	}
	if v := f.Deploy.HealthPath; v != nil {
		if !strings.HasPrefix(*v, "/") {
			warn("deploy.healthPath %q must start with /", *v)
		} else {
			c.HealthPath = v
			did("health check: %s", *v)
		}
	}
	if v := f.Deploy.CPU; v != nil {
		if *v != 256 && *v != 512 && *v != 1024 {
			warn("deploy.cpu %d is not 256, 512 or 1024", *v)
		} else {
			c.CPU = v
			did("cpu: %d", *v)
		}
	}
	if v := f.Deploy.MemoryMB; v != nil {
		if *v != 512 && *v != 1024 && *v != 2048 {
			warn("deploy.memoryMb %d is not 512, 1024 or 2048", *v)
		} else {
			c.MemoryMB = v
			did("memory: %d MB", *v)
		}
	}
	if v := f.Deploy.Replicas; v != nil {
		if *v < 0 || *v > 2 {
			warn("deploy.replicas %d is not 0, 1 or 2", *v)
		} else {
			c.Replicas = v
			did("instances: %d", *v)
		}
	}
	if v := f.Deploy.RequireSignIn; v != nil {
		c.RequireSignIn = v
		did("sign-in: %v", *v)
	}
	if v := f.Deploy.Runtime; v != nil {
		switch *v {
		case "static", "serverless", "container":
			c.Runtime = v
			did("runtime: %s", *v)
		default:
			warn("deploy.runtime %q is not static, serverless or container", *v)
		}
	}
	if v := f.Addons.Database; v != nil {
		c.Database = v
		if *v {
			did("Postgres")
		}
	}
	if v := f.Addons.Redis; v != nil {
		c.Redis = v
		if *v {
			did("Redis")
		}
	}
	if len(f.Addons.Storage) > 0 {
		var on bool
		var obj struct {
			RetentionDays *int `json:"retentionDays"`
		}
		switch {
		case json.Unmarshal(f.Addons.Storage, &on) == nil:
			if on {
				days := 90
				c.StorageWanted, c.StorageDays = true, &days
				did("storage (90 days)")
			}
		case json.Unmarshal(f.Addons.Storage, &obj) == nil:
			days := 90
			if obj.RetentionDays != nil {
				days = *obj.RetentionDays
			}
			if days != 0 && days != 30 && days != 90 && days != 365 {
				warn("addons.storage.retentionDays %d is not 30, 90, 365 or 0 (forever)", days)
			} else {
				c.StorageWanted, c.StorageDays = true, &days
				if days == 0 {
					did("storage (kept forever)")
				} else {
					did("storage (%d days)", days)
				}
			}
		default:
			warn("addons.storage must be true or {\"retentionDays\": 90}")
		}
	}
	if v := f.Schedule.Runs; v != nil {
		if n, err := schedule.Normalize(*v); err != nil {
			warn("schedule.runs: %v", err)
		} else {
			c.Schedule = v
			did("runs %s", n.Text)
		}
	}
	if v := f.Schedule.TimeoutMinutes; v != nil {
		if *v < 1 || *v > 360 {
			warn("schedule.timeoutMinutes %d is not between 1 and 360", *v)
		} else {
			c.TimeoutMinutes = v
			did("time limit: %d min", *v)
		}
	}
	for i, j := range f.Jobs {
		runs := j.Runs
		if runs == "" && j.Schedule != nil {
			runs = *j.Schedule
		}
		switch {
		case j.Name == "" || j.Command == "" || runs == "":
			warn("jobs[%d] needs name, runs and command", i)
		case len(f.Jobs) > 10:
			warn("jobs: at most 10 per app")
		default:
			if _, err := schedule.Normalize(runs); err != nil {
				warn("jobs[%d] (%s): %v", i, j.Name, err)
				continue
			}
			c.Jobs = append(c.Jobs, Job{Name: strings.ToLower(j.Name), Schedule: runs, Command: j.Command, TimeoutMinutes: j.TimeoutMinutes})
			did("job %s", strings.ToLower(j.Name))
		}
	}
	return c, nil
}

// unknownKeys reports keys the file has that the platform does not read, at the
// top level and inside each group, so a misspelling is visible.
func unknownKeys(raw []byte) []string {
	var top map[string]json.RawMessage
	if json.Unmarshal(raw, &top) != nil {
		return nil
	}
	var out []string
	check := func(group string, m map[string]json.RawMessage) {
		allowed := map[string]bool{}
		for _, k := range knownKeys[group] {
			allowed[k] = true
		}
		var bad []string
		for k := range m {
			if !allowed[k] {
				bad = append(bad, k)
			}
		}
		sort.Strings(bad)
		for _, k := range bad {
			if group == "" {
				out = append(out, fmt.Sprintf("unknown key %q", k))
			} else {
				out = append(out, fmt.Sprintf("unknown key %q in %s", k, group))
			}
		}
	}
	check("", top)
	for _, group := range []string{"build", "deploy", "addons", "schedule"} {
		if rawGroup, ok := top[group]; ok {
			var m map[string]json.RawMessage
			if json.Unmarshal(rawGroup, &m) == nil {
				check(group, m)
			} else {
				out = append(out, fmt.Sprintf("%q must be an object", group))
			}
		}
	}
	return out
}
