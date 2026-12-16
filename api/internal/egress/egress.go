// Package egress answers "what did this app's tasks talk to". It joins two
// logs the network stack keeps, both keyed by source IP, against the task
// addresses the control plane records per app:
//
//   - Route 53 Resolver query logs: every name a task looked up, and what
//     it resolved to.
//   - VPC flow logs: every connection by destination IP, port and bytes.
//
// Together those give hostnames and endpoints. They cannot give the path
// inside an HTTPS request, which is encrypted end to end; anything finer
// needs a proxy the apps are pointed at, and TLS interception for paths.
package egress

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"

	"airstrip/api/internal/awsx"
	"airstrip/api/internal/config"
	"airstrip/api/internal/domain"
	"airstrip/api/internal/store"
)

// ErrUnavailable is returned when the control plane has no AWS clients.
var ErrUnavailable = errors.New("egress reports are not available: AWS is not configured on this control plane")

// Range is one of the preset windows the Egress tab offers.
type Range struct {
	Name   string
	Length time.Duration
}

var Ranges = []Range{
	{"1h", time.Hour},
	{"6h", 6 * time.Hour},
	{"24h", 24 * time.Hour},
	{"7d", 7 * 24 * time.Hour},
}

// TaskIPRetention bounds how long recorded task addresses are kept.
const TaskIPRetention = 30 * 24 * time.Hour

// Host is one DNS name the app's tasks looked up.
type Host struct {
	Name      string    `json:"name"`
	Queries   int       `json:"queries"`
	Failed    int       `json:"failed"` // NXDOMAIN, SERVFAIL, ...
	LastSeen  time.Time `json:"lastSeen"`
	Addresses []string  `json:"addresses"` // what it resolved to
}

// Connection is one destination the app's tasks sent traffic to.
type Connection struct {
	Address  string    `json:"address"`
	Port     int       `json:"port"`
	Protocol string    `json:"protocol"`
	Host     string    `json:"host"` // from the DNS answers in the same window, "" if unknown
	Bytes    int64     `json:"bytes"`
	Flows    int       `json:"flows"`
	LastSeen time.Time `json:"lastSeen"`
}

// Report is the Egress tab payload.
type Report struct {
	Range   string    `json:"range"`
	Start   time.Time `json:"start"`
	End     time.Time `json:"end"`
	Enabled bool      `json:"enabled"` // both log groups are configured
	// Note says, in words, why there is nothing to show when the runtime
	// makes no outbound connections (a static site runs nothing).
	Note        string       `json:"note,omitempty"`
	TaskIPs     []string     `json:"taskIps"`
	Hosts       []Host       `json:"hosts"`
	Connections []Connection `json:"connections"`
}

// Service records task addresses and builds reports.
type Service struct {
	cfg   config.Config
	store *store.Store
	aws   *awsx.Clients // nil when AWS is not configured (local dev)
	log   *slog.Logger
}

func New(cfg config.Config, st *store.Store, clients *awsx.Clients, log *slog.Logger) *Service {
	return &Service{cfg: cfg, store: st, aws: clients, log: log}
}

// Enabled reports whether both log groups are wired in.
func (s *Service) Enabled() bool {
	return s.aws != nil && s.cfg.FlowLogGroup != "" && s.cfg.DnsLogGroup != ""
}

// TrackLoop records every running task's address once per interval, so a
// report can attribute traffic from tasks that have since been replaced
// (Spot reclaims, deploys). One control plane replica runs this.
func (s *Service) TrackLoop(ctx context.Context, interval time.Duration) {
	if s.aws == nil {
		return
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if err := s.track(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("egress: record task addresses", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Service) track(ctx context.Context) error {
	tasks, err := s.aws.Egress.RunningTaskIPs(ctx, s.cfg.ECSCluster)
	if err != nil {
		return err
	}
	apps, err := s.store.ListApps(ctx, "")
	if err != nil {
		return err
	}
	byService := make(map[string]string, len(apps))
	for _, a := range apps {
		byService[s.serviceName(a)] = a.ID
	}
	var sightings []store.TaskSighting
	for _, t := range tasks {
		if id, ok := byService[t.Service]; ok {
			sightings = append(sightings, store.TaskSighting{AppID: id, IP: t.IP, TaskARN: t.TaskARN})
		}
	}
	// A serverless app's functions run in a security group of their own,
	// so the VPC interfaces in that group are its addresses.
	for _, a := range apps {
		if a.Runtime.OrDefault() != domain.RuntimeServerless || a.Status == domain.AppStatusDeleting {
			continue
		}
		for _, ip := range s.functionIPs(ctx, a) {
			sightings = append(sightings, store.TaskSighting{AppID: a.ID, IP: ip, TaskARN: "functions"})
		}
	}
	if err := s.store.RecordTaskIPs(ctx, sightings); err != nil {
		return err
	}
	return s.store.PruneTaskIPs(ctx, TaskIPRetention)
}

// functionIPs are a serverless app's VPC interface addresses right now.
func (s *Service) functionIPs(ctx context.Context, app domain.App) []string {
	if s.aws == nil || s.aws.Stacks == nil {
		return nil
	}
	sg, err := s.aws.Stacks.ResourceID(ctx, s.cfg.PlatformName+"-app-"+app.Slug, "SecurityGroup")
	if err != nil || sg == "" {
		return nil
	}
	ips, err := s.aws.Egress.InterfaceIPs(ctx, sg)
	if err != nil {
		s.log.Warn("egress: function addresses", "app", app.Name, "err", err)
		return nil
	}
	return ips
}

func (s *Service) serviceName(app domain.App) string {
	return s.cfg.PlatformName + "-app-" + app.Slug
}

// Report builds the Egress tab for one preset window. It runs two Logs
// Insights queries, which take a few seconds each.
func (s *Service) Report(ctx context.Context, app domain.App, rangeName string) (Report, error) {
	r := Ranges[0]
	for _, cand := range Ranges {
		if cand.Name == rangeName {
			r = cand
		}
	}
	end := time.Now().Truncate(time.Minute)
	start := end.Add(-r.Length)
	rep := Report{Range: r.Name, Start: start, End: end, Enabled: s.Enabled(), TaskIPs: []string{}, Hosts: []Host{}, Connections: []Connection{}}
	if s.aws == nil {
		return rep, ErrUnavailable
	}
	if !app.Runtime.HasServer() {
		rep.Note = "This app is static files on a CDN. It runs no server, so it makes no outbound connections."
		return rep, nil
	}
	if !rep.Enabled {
		return rep, nil
	}

	ips, err := s.addresses(ctx, app, start)
	if err != nil {
		return rep, err
	}
	rep.TaskIPs = ips
	if len(ips) == 0 {
		return rep, nil
	}
	quoted := make([]string, len(ips))
	for i, ip := range ips {
		quoted[i] = strconv.Quote(ip)
	}
	list := strings.Join(quoted, ", ")

	// DNS: raw rows, aggregated here so the answers double as an IP -> name
	// map for the connections below.
	dnsQuery := fmt.Sprintf(`fields @timestamp, query_name, rcode, answers.0.Rdata, answers.1.Rdata, answers.2.Rdata, answers.3.Rdata
| filter srcaddr in [%s]
| limit 10000`, list)
	rows, err := s.aws.Egress.Query(ctx, s.cfg.DnsLogGroup, dnsQuery, start, end, 10000)
	if err != nil {
		return rep, fmt.Errorf("dns query log: %w", err)
	}
	hosts := map[string]*Host{}
	addrHost := map[string]string{}
	for _, row := range rows {
		name := strings.TrimSuffix(row["query_name"], ".")
		if name == "" {
			continue
		}
		h := hosts[name]
		if h == nil {
			h = &Host{Name: name, Addresses: []string{}}
			hosts[name] = h
		}
		h.Queries++
		if rc := row["rcode"]; rc != "" && rc != "NOERROR" {
			h.Failed++
		}
		if ts := parseTime(row["@timestamp"]); ts.After(h.LastSeen) {
			h.LastSeen = ts
		}
		for _, k := range []string{"answers.0.Rdata", "answers.1.Rdata", "answers.2.Rdata", "answers.3.Rdata"} {
			v := row[k]
			if v == "" || net.ParseIP(v) == nil {
				continue
			}
			if _, seen := addrHost[v]; !seen {
				addrHost[v] = name
			}
			if !contains(h.Addresses, v) {
				h.Addresses = append(h.Addresses, v)
			}
		}
	}
	for _, h := range hosts {
		sort.Strings(h.Addresses)
		rep.Hosts = append(rep.Hosts, *h)
	}
	sort.Slice(rep.Hosts, func(i, j int) bool {
		if rep.Hosts[i].Queries != rep.Hosts[j].Queries {
			return rep.Hosts[i].Queries > rep.Hosts[j].Queries
		}
		return rep.Hosts[i].Name < rep.Hosts[j].Name
	})

	// Flow: accepted, outbound, leaving the VPC. Replies come back as
	// separate records with the peer as source, so filtering on our
	// addresses as source keeps only what the task initiated.
	inVpc := ""
	if s.cfg.VpcCIDR != "" {
		inVpc = fmt.Sprintf(` and not isIpv4InSubnet(dstAddr, %s)`, strconv.Quote(s.cfg.VpcCIDR))
	}
	flowQuery := fmt.Sprintf(`filter srcAddr in [%s] and action = "ACCEPT"%s
| stats sum(bytes) as bytes, count(*) as flows, max(@timestamp) as last by dstAddr, dstPort, protocol
| sort bytes desc
| limit 500`, list, inVpc)
	rows, err = s.aws.Egress.Query(ctx, s.cfg.FlowLogGroup, flowQuery, start, end, 500)
	if err != nil {
		return rep, fmt.Errorf("flow log: %w", err)
	}
	for _, row := range rows {
		addr := row["dstAddr"]
		if addr == "" {
			continue
		}
		port, _ := strconv.Atoi(row["dstPort"])
		bytes, _ := strconv.ParseFloat(row["bytes"], 64)
		flows, _ := strconv.ParseFloat(row["flows"], 64)
		rep.Connections = append(rep.Connections, Connection{
			Address:  addr,
			Port:     port,
			Protocol: protocolName(row["protocol"]),
			Host:     addrHost[addr],
			Bytes:    int64(bytes),
			Flows:    int(flows),
			LastSeen: parseTime(row["last"]),
		})
	}
	return rep, nil
}

// addresses is every address the app's tasks held in the window: what was
// recorded, plus whatever is running right now (covers a fresh boot).
func (s *Service) addresses(ctx context.Context, app domain.App, since time.Time) ([]string, error) {
	ips, err := s.store.TaskIPsSince(ctx, app.ID, since)
	if err != nil {
		return nil, err
	}
	if app.Runtime.OrDefault() == domain.RuntimeServerless {
		for _, ip := range s.functionIPs(ctx, app) {
			if !contains(ips, ip) {
				ips = append(ips, ip)
			}
		}
	} else if live, err := s.aws.Egress.RunningTaskIPs(ctx, s.cfg.ECSCluster); err == nil {
		svc := s.serviceName(app)
		for _, t := range live {
			if t.Service == svc && !contains(ips, t.IP) {
				ips = append(ips, t.IP)
			}
		}
	}
	sort.Strings(ips)
	if len(ips) > 200 {
		ips = ips[:200]
	}
	return ips, nil
}

func protocolName(n string) string {
	switch n {
	case "6":
		return "tcp"
	case "17":
		return "udp"
	case "1":
		return "icmp"
	}
	return n
}

// parseTime accepts the two shapes Logs Insights emits: "2006-01-02
// 15:04:05.000" for fields, and epoch milliseconds for aggregates.
func parseTime(v string) time.Time {
	if v == "" {
		return time.Time{}
	}
	if t, err := time.Parse("2006-01-02 15:04:05.000", v); err == nil {
		return t.UTC()
	}
	if ms, err := strconv.ParseFloat(v, 64); err == nil {
		return time.UnixMilli(int64(ms)).UTC()
	}
	return time.Time{}
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
