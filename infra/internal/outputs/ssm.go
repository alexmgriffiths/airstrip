package outputs

import "airstrip/infra/internal/config"

// CoreSSM is the parameter-name contract between the core stacks and
// everything that consumes them (the control plane, per-app stacks, the
// bastion, CI). Every name lives under /{platform}/{stage}/ so IAM scoping is
// a single prefix grant.
type CoreSSM struct {
	AppName string
	Stage   string
}

func NewCoreSSM(core config.CoreConfig) CoreSSM {
	return CoreSSM{AppName: core.AppName, Stage: core.Stage}
}

func (p CoreSSM) root() string {
	return "/" + p.AppName + "/" + p.Stage
}

// --- network ---------------------------------------------------------------

func (p CoreSSM) VpcId() string            { return p.root() + "/vpc/id" }
func (p CoreSSM) PrivateSubnetIds() string { return p.root() + "/vpc/subnets/private" }
func (p CoreSSM) PublicSubnetIds() string  { return p.root() + "/vpc/subnets/public" }
func (p CoreSSM) IsolatedSubnetIds() string {
	return p.root() + "/vpc/subnets/isolated"
}
func (p CoreSSM) AvailabilityZones() string { return p.root() + "/vpc/azs" }

// --- platform --------------------------------------------------------------

func (p CoreSSM) ClusterArn() string  { return p.root() + "/ecs/cluster/arn" }
func (p CoreSSM) ClusterName() string { return p.root() + "/ecs/cluster/name" }
func (p CoreSSM) ServiceDiscoveryNamespaceName() string {
	return p.root() + "/sd/namespace/name"
}
func (p CoreSSM) ServiceDiscoveryNamespaceId() string {
	return p.root() + "/sd/namespace/id"
}

// --- edge ------------------------------------------------------------------

func (p CoreSSM) AlbArn() string              { return p.root() + "/alb/arn" }
func (p CoreSSM) AlbHttpsListenerArn() string { return p.root() + "/alb/listener/https/arn" }
func (p CoreSSM) AlbDnsName() string          { return p.root() + "/alb/dnsName" }
func (p CoreSSM) AlbSecurityGroupId() string  { return p.root() + "/alb/sgId" }
func (p CoreSSM) AlbCertArn() string          { return p.root() + "/alb/cert/arn" }
func (p CoreSSM) BaseDomain() string          { return p.root() + "/edge/baseDomain" }

// --- cdn (the edge, docs/adr/0001) ------------------------------------------

func (p CoreSSM) CdnSitesBucket() string           { return p.root() + "/cdn/sitesBucket" }
func (p CoreSSM) CdnKeyValueStoreArn() string      { return p.root() + "/cdn/kvsArn" }
func (p CoreSSM) CdnConnectionGroupID() string     { return p.root() + "/cdn/connectionGroupId" }
func (p CoreSSM) CdnRoutingEndpoint() string       { return p.root() + "/cdn/routingEndpoint" }
func (p CoreSSM) CdnDistribution(rt string) string { return p.root() + "/cdn/distribution/" + rt }
func (p CoreSSM) CdnLogGroup() string              { return p.root() + "/cdn/logGroup" }
func (p CoreSSM) CdnOriginSecretArn() string       { return p.root() + "/cdn/originSecretArn" }

// --- data ------------------------------------------------------------------

func (p CoreSSM) DatabaseHost() string            { return p.root() + "/db/host" }
func (p CoreSSM) DatabasePort() string            { return p.root() + "/db/port" }
func (p CoreSSM) DatabaseName() string            { return p.root() + "/db/name" }
func (p CoreSSM) DatabaseSecurityGroupId() string { return p.root() + "/db/sgId" }
func (p CoreSSM) DatabaseSecretArn() string       { return p.root() + "/db/secretArn" }

// --- pooler ----------------------------------------------------------------

// PoolerRoot holds what the connection pooler needs and what apps need to
// trust it. The control plane writes all four at boot when they are still
// placeholders; the pooler tasks read them as ECS secrets.
func (p CoreSSM) PoolerRoot() string         { return p.root() + "/pooler" }
func (p CoreSSM) PoolerAuthPassword() string { return p.PoolerRoot() + "/auth-password" }
func (p CoreSSM) PoolerTLSCert() string      { return p.PoolerRoot() + "/tls-cert" }
func (p CoreSSM) PoolerTLSKey() string       { return p.PoolerRoot() + "/tls-key" }

// --- telemetry -------------------------------------------------------------

// TelemetryRoot holds what the self-hosted telemetry backend (OpenObserve,
// the telemetry stack) needs: its root login and its metadata database
// connection string. The control plane writes both at boot when they are
// still placeholders; the telemetry task reads them as ECS secrets.
func (p CoreSSM) TelemetryRoot() string         { return p.root() + "/telemetry" }
func (p CoreSSM) TelemetryRootPassword() string { return p.TelemetryRoot() + "/root-password" }
func (p CoreSSM) TelemetryMetaDSN() string      { return p.TelemetryRoot() + "/meta-dsn" }

// PoolerCACert and PoolerCAKey are the private CA that signs the pooler's
// certificate. The certificate is not secret (every build appends it to the
// certificate bundle in the image) but is stored the same way for one code
// path; the key never leaves SSM except into the control plane.
func (p CoreSSM) PoolerCACert() string { return p.PoolerRoot() + "/ca-cert" }
func (p CoreSSM) PoolerCAKey() string  { return p.PoolerRoot() + "/ca-key" }

// --- bastion ---------------------------------------------------------------

func (p CoreSSM) BastionInstanceId() string      { return p.root() + "/bastion/instanceId" }
func (p CoreSSM) BastionSecurityGroupId() string { return p.root() + "/bastion/sgId" }

// --- oidc ------------------------------------------------------------------

func (p CoreSSM) GitHubActionsRoleArn() string { return p.root() + "/oidc/github/role/arn" }

// --- build -----------------------------------------------------------------

func (p CoreSSM) BuildProjectName() string { return p.root() + "/build/project/name" }
func (p CoreSSM) BuildLogGroup() string    { return p.root() + "/build/logGroup" }

// BuildTokenPrefix is where the control plane parks short-lived GitHub
// installation tokens for CodeBuild to read (one SecureString per build,
// deleted when the build finishes).
func (p CoreSSM) BuildTokenPrefix() string { return p.root() + "/build/tokens" }

// --- control plane ---------------------------------------------------------

func (p CoreSSM) ControlPlaneRepoUri() string     { return p.root() + "/control-plane/ecr/uri" }
func (p CoreSSM) ControlPlaneServiceName() string { return p.root() + "/control-plane/ecs/service" }
func (p CoreSSM) AppStackRoleArn() string         { return p.root() + "/control-plane/appStackRoleArn" }

// ControlPlaneParamPrefix holds the control plane's own secrets (GitHub
// App key and OAuth client, session key). Created as placeholders by
// scripts/bootstrap-params.sh, filled in by /setup/github or an operator.
func (p CoreSSM) ControlPlaneParamPrefix() string {
	return p.root() + "/control-plane"
}

// --- dex -------------------------------------------------------------------

// DexParamPrefix holds the identity broker's own credentials (the Google
// OAuth client apps sign in through). Placeholders from bootstrap-params.sh.
func (p CoreSSM) DexParamPrefix() string { return p.root() + "/dex" }

// --- workspaces ------------------------------------------------------------

// WorkspacesRoot is the parent of every per-workspace prefix, e.g.
// /{platform}/{stage}/workspaces/{workspaceId}/SLACK_WEBHOOK_URL. Only the
// control plane reads and writes here.
func (p CoreSSM) WorkspacesRoot() string { return p.root() + "/workspaces" }

// --- apps ------------------------------------------------------------------

// AppsRoot is the parent of every per-app prefix.
func (p CoreSSM) AppsRoot() string { return p.root() + "/apps" }

// AppParamPrefix is the SSM prefix under which one app's parameters live,
// e.g. /{platform}/{stage}/apps/{slug}/DATABASE_URL. The control plane writes
// SecureString parameters here; the app's task role can read only its own
// prefix. This is the only place app secrets ever exist.
func (p CoreSSM) AppParamPrefix(appSlug string) string {
	return p.AppsRoot() + "/" + appSlug
}
