package httpserver

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"airstrip/api/internal/auth"
	"airstrip/api/internal/deploy"
	"airstrip/api/internal/domain"
)

// Scheduled jobs: docs/API.md "Jobs".

type jobJSON struct {
	Name               string    `json:"name"`
	Schedule           string    `json:"schedule"`
	ScheduleExpression string    `json:"scheduleExpression"`
	ScheduleText       string    `json:"scheduleText"`
	Command            string    `json:"command"`
	TimeoutMinutes     int       `json:"timeoutMinutes"`
	Enabled            bool      `json:"enabled"`
	CreatedBy          string    `json:"createdBy"`
	CreatedAt          time.Time `json:"createdAt"`
	UpdatedAt          time.Time `json:"updatedAt"`
}

type jobRunJSON struct {
	TaskID      string     `json:"taskId"`
	Job         string     `json:"job"`
	Trigger     string     `json:"trigger"`
	TriggeredBy string     `json:"triggeredBy"`
	Status      string     `json:"status"`
	ExitCode    *int       `json:"exitCode"`
	Reason      string     `json:"reason"`
	StartedAt   time.Time  `json:"startedAt"`
	StoppedAt   *time.Time `json:"stoppedAt"`
}

func toJob(j domain.CronJob) jobJSON {
	return jobJSON{
		Name: j.Name, Schedule: j.Schedule, ScheduleExpression: j.ScheduleExpr, ScheduleText: j.ScheduleText,
		Command: j.Command, TimeoutMinutes: j.TimeoutMinutes, Enabled: j.Enabled,
		CreatedBy: j.CreatedBy, CreatedAt: j.CreatedAt, UpdatedAt: j.UpdatedAt,
	}
}

func toJobRun(r domain.CronRun) jobRunJSON {
	return jobRunJSON{
		TaskID: r.TaskID(), Job: r.JobName, Trigger: r.Trigger, TriggeredBy: r.TriggeredBy,
		Status: string(r.Status), ExitCode: r.ExitCode, Reason: r.Reason, StartedAt: r.StartedAt, StoppedAt: r.StoppedAt,
	}
}

type jobBody struct {
	Name           string `json:"name"`
	Schedule       string `json:"schedule"`
	Command        string `json:"command"`
	TimeoutMinutes int    `json:"timeoutMinutes"`
	Enabled        *bool  `json:"enabled"`
}

func (b jobBody) input() deploy.JobInput {
	return deploy.JobInput{Name: b.Name, Schedule: b.Schedule, Command: b.Command, TimeoutMinutes: b.TimeoutMinutes, Enabled: b.Enabled}
}

func (s *Server) failJob(w http.ResponseWriter, err error) {
	if errors.Is(err, deploy.ErrBadJob) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.fail(w, err)
}

func (s *Server) handleListJobs(w http.ResponseWriter, r *http.Request, app domain.App) {
	jobs, err := s.deploy.ListJobs(r.Context(), app)
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]jobJSON, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, toJob(j))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCreateJob(w http.ResponseWriter, r *http.Request, app domain.App) {
	u, _ := auth.UserFrom(r.Context())
	var b jobBody
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	job, err := s.deploy.CreateJob(r.Context(), u, app, b.input())
	if err != nil {
		s.failJob(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, toJob(job))
}

func (s *Server) handleUpdateJob(w http.ResponseWriter, r *http.Request, app domain.App) {
	u, _ := auth.UserFrom(r.Context())
	var b jobBody
	if err := decode(w, r, &b); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	job, err := s.deploy.UpdateJob(r.Context(), u, app, r.PathValue("job"), b.input())
	if err != nil {
		s.failJob(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toJob(job))
}

func (s *Server) handleDeleteJob(w http.ResponseWriter, r *http.Request, app domain.App) {
	u, _ := auth.UserFrom(r.Context())
	if err := s.deploy.DeleteJob(r.Context(), u, app, r.PathValue("job")); err != nil {
		s.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRunJob(w http.ResponseWriter, r *http.Request, app domain.App) {
	u, _ := auth.UserFrom(r.Context())
	run, err := s.deploy.RunJob(r.Context(), u, app, r.PathValue("job"))
	if err != nil {
		s.failJob(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, toJobRun(run))
}

func (s *Server) handleListJobRuns(w http.ResponseWriter, r *http.Request, app domain.App) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	runs, err := s.deploy.ListJobRuns(r.Context(), app, limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	out := make([]jobRunJSON, 0, len(runs))
	for _, run := range runs {
		out = append(out, toJobRun(run))
	}
	writeJSON(w, http.StatusOK, out)
}
