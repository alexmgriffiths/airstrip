package outputs

import "runway/infra/internal/config"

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

// --- data ------------------------------------------------------------------

func (p CoreSSM) DatabaseHost() string            { return p.root() + "/db/host" }
func (p CoreSSM) DatabasePort() string            { return p.root() + "/db/port" }
func (p CoreSSM) DatabaseName() string            { return p.root() + "/db/name" }
func (p CoreSSM) DatabaseSecurityGroupId() string { return p.root() + "/db/sgId" }
func (p CoreSSM) DatabaseSecretArn() string       { return p.root() + "/db/secretArn" }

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

// ControlPlaneParamPrefix holds the control plane's own secrets
// (GitHub App key, Google OAuth client secret, session key). Created as
// placeholders by scripts/bootstrap-params.sh, filled in by an admin.
func (p CoreSSM) ControlPlaneParamPrefix() string {
	return p.root() + "/control-plane"
}

// --- apps ------------------------------------------------------------------

// AppsRoot is the parent of every per-app prefix.
func (p CoreSSM) AppsRoot() string { return p.root() + "/apps" }

// AppParamPrefix is the SSM prefix under which one app's parameters live,
// e.g. /runway/sandbox/apps/{app}/DATABASE_URL. The control plane writes
// SecureString parameters here; the app's task role can read only its own
// prefix. This is the only place app secrets ever exist.
func (p CoreSSM) AppParamPrefix(appName string) string {
	return p.AppsRoot() + "/" + appName
}
