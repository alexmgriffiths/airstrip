package stacks

import (
	"fmt"
	"strings"

	"airstrip/infra/internal/config"
	iconst "airstrip/infra/internal/constructs"
	"airstrip/infra/internal/outputs"

	"github.com/aws/aws-cdk-go/awscdk/v2"
	"github.com/aws/aws-cdk-go/awscdk/v2/awscloudfront"
	"github.com/aws/aws-cdk-go/awscdk/v2/awscloudfrontorigins"
	"github.com/aws/aws-cdk-go/awscdk/v2/awslogs"
	"github.com/aws/aws-cdk-go/awscdk/v2/awss3"
	"github.com/aws/aws-cdk-go/awscdk/v2/awss3deployment"
	"github.com/aws/aws-cdk-go/awscdk/v2/awssecretsmanager"
	"github.com/aws/constructs-go/constructs/v10"
	"github.com/aws/jsii-runtime-go"
)

type CdnStackProps struct {
	awscdk.StackProps
	Core config.CoreConfig
	// AlbDnsName is where the container distribution forwards to, by way of
	// the alb.{BaseDomain} record the operator points at it.
	AlbDnsName string
	// PlatformFilesPath is builder/serverless in this repo: the function
	// wrappers every serverless build packages, uploaded to the sites bucket.
	PlatformFilesPath string
	// DexEnabled adds the broker's hostname as a tenant of the container
	// distribution; TelemetryEnabled does the same for the telemetry backend.
	DexEnabled       bool
	TelemetryEnabled bool
}

type CdnStack struct {
	awscdk.Stack
	SitesBucket              awss3.Bucket
	KeyValueStoreArn         string
	ConnectionGroupID        string
	StaticDistributionID     string
	ServerlessDistributionID string
	ContainerDistributionID  string
	LogGroupName             string
	OriginSecretArn          string
}

// NewCdnStack is the front door (docs/adr/0001): one connection group the
// wildcard CNAME points at, and three multi-tenant distributions, one per
// runtime. Every app hostname is a tenant of one of them, created by the
// control plane; the control plane's own hostname is a tenant here.
//
//   - static: an S3 origin; a function resolves the hostname to the
//     deployment's prefix from the key-value store and serves files.
//   - serverless: the same S3 origin for assets plus two Lambda function
//     URL origins whose hostnames are tenant parameters; the function
//     routes asset paths to S3 and stamps x-forwarded-host.
//   - container: the load balancer, with the viewer's Host forwarded so it
//     routes as it always has.
//
// The serverless origins carry x-origin-verify, a secret the functions
// check, so a function URL is useless without the edge in front of it.
func NewCdnStack(scope constructs.Construct, id string, props *CdnStackProps) *CdnStack {
	stack := awscdk.NewStack(scope, jsii.String(id), &props.StackProps)
	core := props.Core
	ssm := outputs.NewCoreSSM(core)
	name := core.AppName + "-" + core.Stage

	// --- the sites bucket: static builds, serverless artifacts, ISR caches --
	sites := awss3.NewBucket(stack, jsii.String("Sites"), &awss3.BucketProps{
		BucketName:        jsii.String(name + "-sites-" + *stack.Account()),
		BlockPublicAccess: awss3.BlockPublicAccess_BLOCK_ALL(),
		Encryption:        awss3.BucketEncryption_S3_MANAGED,
		EnforceSSL:        jsii.Bool(true),
		RemovalPolicy:     awscdk.RemovalPolicy_RETAIN,
		LifecycleRules: &[]*awss3.LifecycleRule{{
			// ISR caches are rebuilt on demand; artifacts are pruned by the control plane.
			AbortIncompleteMultipartUploadAfter: awscdk.Duration_Days(jsii.Number(7)),
		}},
	})
	// The platform's pages and the function wrappers, under _platform/.
	awss3deployment.NewBucketDeployment(stack, jsii.String("PlatformFiles"), &awss3deployment.BucketDeploymentProps{
		Sources:              &[]awss3deployment.ISource{awss3deployment.Source_Asset(jsii.String(props.PlatformFilesPath), nil), awss3deployment.Source_Data(jsii.String("404.html"), jsii.String(notFoundPage(core)), nil), awss3deployment.Source_Data(jsii.String("paused.html"), jsii.String(pausedPage(core)), nil)},
		DestinationBucket:    sites,
		DestinationKeyPrefix: jsii.String("_platform/"),
		Prune:                jsii.Bool(false),
	})

	// Retained for stack/export compatibility during migration. New releases
	// use independent per-app SSM keys; neither origins nor functions read this.
	originSecret := awssecretsmanager.NewSecret(stack, jsii.String("OriginSecret"), &awssecretsmanager.SecretProps{
		SecretName:  jsii.String(core.AppName + "/" + core.Stage + "/edge-origin"),
		Description: jsii.String("x-origin-verify header the edge sends to serverless origins"),
		GenerateSecretString: &awssecretsmanager.SecretStringGenerator{
			ExcludePunctuation: jsii.Bool(true),
			PasswordLength:     jsii.Number(48),
		},
	})
	originSecret.ApplyRemovalPolicy(awscdk.RemovalPolicy_RETAIN)

	// --- the key-value store and the two functions -------------------------
	kvs := awscloudfront.NewKeyValueStore(stack, jsii.String("Entries"), &awscloudfront.KeyValueStoreProps{
		KeyValueStoreName: jsii.String(name + "-entries"),
		Comment:           jsii.String("one entry per hostname: which build to serve, how, and whether it is paused"),
	})
	staticFn := awscloudfront.NewFunction(stack, jsii.String("StaticRouter"), &awscloudfront.FunctionProps{
		FunctionName:  jsii.String(name + "-static"),
		Code:          awscloudfront.FunctionCode_FromInline(jsii.String(edgeFunction(kvs, "static"))),
		Runtime:       awscloudfront.FunctionRuntime_JS_2_0(),
		KeyValueStore: kvs,
	})
	assetsFn := awscloudfront.NewFunction(stack, jsii.String("ServerlessAssets"), &awscloudfront.FunctionProps{
		FunctionName:  jsii.String(name + "-serverless-assets"),
		Code:          awscloudfront.FunctionCode_FromInline(jsii.String(edgeFunction(kvs, "assets"))),
		Runtime:       awscloudfront.FunctionRuntime_JS_2_0(),
		KeyValueStore: kvs,
	})
	serverFn := awscloudfront.NewFunction(stack, jsii.String("ServerlessServer"), &awscloudfront.FunctionProps{
		FunctionName:  jsii.String(name + "-serverless-server"),
		Code:          awscloudfront.FunctionCode_FromInline(jsii.String(edgeFunction(kvs, "server"))),
		Runtime:       awscloudfront.FunctionRuntime_JS_2_0(),
		KeyValueStore: kvs,
	})

	// --- policies -------------------------------------------------------------
	// Whatever a cache policy puts in the key is also forwarded to the
	// origin, so the viewer's Host is in a key only where the origin wants
	// it: the load balancer routes by it; a function URL refuses any Host
	// but its own, and S3 wants none.
	//
	// Static objects: the origin decides through Cache-Control; the key is
	// the path, which the function has already rewritten to the tenant's
	// own prefix, so nothing is shared between sites.
	staticCache := awscloudfront.NewCachePolicy(stack, jsii.String("StaticCache"), &awscloudfront.CachePolicyProps{
		CachePolicyName:            jsii.String(name + "-static"),
		DefaultTtl:                 awscdk.Duration_Seconds(jsii.Number(0)),
		MinTtl:                     awscdk.Duration_Seconds(jsii.Number(0)),
		MaxTtl:                     awscdk.Duration_Days(jsii.Number(365)),
		EnableAcceptEncodingGzip:   jsii.Bool(true),
		EnableAcceptEncodingBrotli: jsii.Bool(true),
		HeaderBehavior:             awscloudfront.CacheHeaderBehavior_None(),
		QueryStringBehavior:        awscloudfront.CacheQueryStringBehavior_None(),
		CookieBehavior:             awscloudfront.CacheCookieBehavior_None(),
	})
	// Dynamic origins: nothing cached unless the origin says so; every
	// query string and cookie is part of the key so nothing leaks between
	// viewers. The container distribution keys on the viewer's Host (the
	// load balancer routes by it); the serverless one on x-forwarded-host,
	// which its function stamps, because a function URL needs its own Host.
	dynamicCache := func(id, keyHeader string) awscloudfront.CachePolicy {
		return awscloudfront.NewCachePolicy(stack, jsii.String(id), &awscloudfront.CachePolicyProps{
			CachePolicyName:            jsii.String(name + "-" + strings.ToLower(id)),
			DefaultTtl:                 awscdk.Duration_Seconds(jsii.Number(0)),
			MinTtl:                     awscdk.Duration_Seconds(jsii.Number(0)),
			MaxTtl:                     awscdk.Duration_Days(jsii.Number(1)),
			EnableAcceptEncodingGzip:   jsii.Bool(true),
			EnableAcceptEncodingBrotli: jsii.Bool(true),
			HeaderBehavior:             awscloudfront.CacheHeaderBehavior_AllowList(jsii.String(keyHeader), jsii.String("Authorization"), jsii.String("Accept"), jsii.String("Origin"), jsii.String("x-airstrip-release"), jsii.String("rsc"), jsii.String("next-router-state-tree"), jsii.String("next-router-prefetch"), jsii.String("next-url")),
			QueryStringBehavior:        awscloudfront.CacheQueryStringBehavior_All(),
			CookieBehavior:             awscloudfront.CacheCookieBehavior_All(),
		})
	}
	containerCache := awscloudfront.CachePolicy_CACHING_DISABLED()
	serverlessCache := dynamicCache("ServerlessCache", "x-forwarded-host")

	// --- origins ---------------------------------------------------------------
	oac := awscloudfront.NewS3OriginAccessControl(stack, jsii.String("SitesOAC"), &awscloudfront.S3OriginAccessControlProps{})
	s3Origin := func(scopeID string) awscloudfront.IOrigin {
		return awscloudfrontorigins.S3BucketOrigin_WithOriginAccessControl(sites, &awscloudfrontorigins.S3BucketOriginWithOACProps{
			OriginId:            jsii.String(scopeID),
			OriginAccessControl: oac,
			OriginAccessLevels:  &[]awscloudfront.AccessLevel{awscloudfront.AccessLevel_READ, awscloudfront.AccessLevel_LIST},
		})
	}
	albOrigin := awscloudfrontorigins.NewHttpOrigin(jsii.String("alb."+core.BaseDomain), &awscloudfrontorigins.HttpOriginProps{
		OriginId:           jsii.String("alb"),
		ProtocolPolicy:     awscloudfront.OriginProtocolPolicy_HTTPS_ONLY,
		OriginSslProtocols: &[]awscloudfront.OriginSslPolicy{awscloudfront.OriginSslPolicy_TLS_V1_2},
		ReadTimeout:        awscdk.Duration_Seconds(jsii.Number(60)),
	})
	lambdaOrigin := func(param, oid string) awscloudfront.IOrigin {
		return awscloudfrontorigins.NewHttpOrigin(jsii.String("{{"+param+"}}"), &awscloudfrontorigins.HttpOriginProps{
			OriginId:       jsii.String(oid),
			ProtocolPolicy: awscloudfront.OriginProtocolPolicy_HTTPS_ONLY,
			ReadTimeout:    awscdk.Duration_Seconds(jsii.Number(60)),
		})
	}

	tenantParams := func(names ...string) *[]interface{} {
		var defs []interface{}
		for _, n := range names {
			defs = append(defs, &awscloudfront.CfnDistribution_ParameterDefinitionProperty{
				Name: jsii.String(n),
				Definition: &awscloudfront.CfnDistribution_DefinitionProperty{StringSchema: &awscloudfront.CfnDistribution_StringSchemaProperty{
					Required: jsii.Bool(false), DefaultValue: jsii.String("unset.lambda-url.us-east-1.on.aws"), Comment: jsii.String(n),
				}},
			})
		}
		return &defs
	}
	// A multi-tenant distribution has no certificate or aliases of its own:
	// each tenant carries its domains and certificate.
	multiTenant := func(d awscloudfront.Distribution, params ...string) {
		cfn := d.Node().DefaultChild().(awscloudfront.CfnDistribution)
		cfn.AddPropertyOverride(jsii.String("DistributionConfig.ConnectionMode"), jsii.String("tenant-only"))
		cfn.AddPropertyDeletionOverride(jsii.String("DistributionConfig.Aliases"))
		cfn.AddPropertyDeletionOverride(jsii.String("DistributionConfig.ViewerCertificate"))
		if len(params) > 0 {
			cfn.AddPropertyOverride(jsii.String("DistributionConfig.TenantConfig"), &awscloudfront.CfnDistribution_TenantConfigProperty{ParameterDefinitions: tenantParams(params...)})
		}
	}

	staticDist := awscloudfront.NewDistribution(stack, jsii.String("StaticDist"), &awscloudfront.DistributionProps{
		Comment: jsii.String(name + " static sites"),
		DefaultBehavior: &awscloudfront.BehaviorOptions{
			Origin:               s3Origin("sites"),
			CachePolicy:          staticCache,
			ViewerProtocolPolicy: awscloudfront.ViewerProtocolPolicy_REDIRECT_TO_HTTPS,
			Compress:             jsii.Bool(true),
			FunctionAssociations: &[]*awscloudfront.FunctionAssociation{{Function: staticFn, EventType: awscloudfront.FunctionEventType_VIEWER_REQUEST}},
		},
		ErrorResponses: &[]*awscloudfront.ErrorResponse{
			{HttpStatus: jsii.Number(403), ResponseHttpStatus: jsii.Number(404), ResponsePagePath: jsii.String("/_platform/404.html"), Ttl: awscdk.Duration_Seconds(jsii.Number(10))},
			{HttpStatus: jsii.Number(404), ResponseHttpStatus: jsii.Number(404), ResponsePagePath: jsii.String("/_platform/404.html"), Ttl: awscdk.Duration_Seconds(jsii.Number(10))},
		},
		HttpVersion:            awscloudfront.HttpVersion_HTTP2_AND_3,
		EnableIpv6:             jsii.Bool(true),
		MinimumProtocolVersion: awscloudfront.SecurityPolicyProtocol_TLS_V1_2_2021,
	})
	multiTenant(staticDist)

	assetBehavior := &awscloudfront.AddBehaviorOptions{
		CachePolicy:          staticCache,
		ViewerProtocolPolicy: awscloudfront.ViewerProtocolPolicy_REDIRECT_TO_HTTPS,
		Compress:             jsii.Bool(true),
		FunctionAssociations: &[]*awscloudfront.FunctionAssociation{{Function: assetsFn, EventType: awscloudfront.FunctionEventType_VIEWER_REQUEST}},
	}
	serverlessDist := awscloudfront.NewDistribution(stack, jsii.String("ServerlessDist"), &awscloudfront.DistributionProps{
		Comment: jsii.String(name + " serverless apps"),
		DefaultBehavior: &awscloudfront.BehaviorOptions{
			Origin:               lambdaOrigin("serverHost", "server"),
			CachePolicy:          serverlessCache,
			OriginRequestPolicy:  awscloudfront.OriginRequestPolicy_ALL_VIEWER_EXCEPT_HOST_HEADER(),
			AllowedMethods:       awscloudfront.AllowedMethods_ALLOW_ALL(),
			ViewerProtocolPolicy: awscloudfront.ViewerProtocolPolicy_REDIRECT_TO_HTTPS,
			Compress:             jsii.Bool(true),
			FunctionAssociations: &[]*awscloudfront.FunctionAssociation{{Function: serverFn, EventType: awscloudfront.FunctionEventType_VIEWER_REQUEST}},
		},
		HttpVersion:            awscloudfront.HttpVersion_HTTP2_AND_3,
		EnableIpv6:             jsii.Bool(true),
		MinimumProtocolVersion: awscloudfront.SecurityPolicyProtocol_TLS_V1_2_2021,
	})
	serverlessDist.AddBehavior(jsii.String("/_next/image*"), lambdaOrigin("imageHost", "image"), &awscloudfront.AddBehaviorOptions{
		CachePolicy:          serverlessCache,
		OriginRequestPolicy:  awscloudfront.OriginRequestPolicy_ALL_VIEWER_EXCEPT_HOST_HEADER(),
		ViewerProtocolPolicy: awscloudfront.ViewerProtocolPolicy_REDIRECT_TO_HTTPS,
		Compress:             jsii.Bool(true),
		FunctionAssociations: &[]*awscloudfront.FunctionAssociation{{Function: serverFn, EventType: awscloudfront.FunctionEventType_VIEWER_REQUEST}},
	})
	// The adapters' hashed assets and the public folder's usual file types
	// come from S3 under the deployment's prefix; everything else is the app.
	assetOrigin := s3Origin("assets")
	for _, pattern := range []string{"/_next/static/*", "/_nuxt/*"} {
		serverlessDist.AddBehavior(jsii.String(pattern), assetOrigin, assetBehavior)
	}

	multiTenant(serverlessDist, "serverHost", "imageHost")

	containerDist := awscloudfront.NewDistribution(stack, jsii.String("ContainerDist"), &awscloudfront.DistributionProps{
		Comment: jsii.String(name + " container apps and the control plane"),
		DefaultBehavior: &awscloudfront.BehaviorOptions{
			Origin:               albOrigin,
			CachePolicy:          containerCache,
			OriginRequestPolicy:  awscloudfront.OriginRequestPolicy_ALL_VIEWER(),
			AllowedMethods:       awscloudfront.AllowedMethods_ALLOW_ALL(),
			ViewerProtocolPolicy: awscloudfront.ViewerProtocolPolicy_REDIRECT_TO_HTTPS,
			Compress:             jsii.Bool(true),
		},
		HttpVersion:            awscloudfront.HttpVersion_HTTP2_AND_3,
		EnableIpv6:             jsii.Bool(true),
		MinimumProtocolVersion: awscloudfront.SecurityPolicyProtocol_TLS_V1_2_2021,
	})
	multiTenant(containerDist)

	// --- the connection group: the DNS entry point -------------------------
	group := awscloudfront.NewCfnConnectionGroup(stack, jsii.String("ConnectionGroup"), &awscloudfront.CfnConnectionGroupProps{
		Name:        jsii.String(name),
		Enabled:     jsii.Bool(true),
		Ipv6Enabled: jsii.Bool(true),
	})

	// The control plane and the broker are tenants of the container
	// distribution, made here so the platform serves before its first app.
	tenant := func(id, host string) {
		awscloudfront.NewCfnDistributionTenant(stack, jsii.String(id), &awscloudfront.CfnDistributionTenantProps{
			DistributionId:    containerDist.DistributionId(),
			ConnectionGroupId: group.AttrId(),
			Name:              jsii.String(strings.ReplaceAll(host, ".", "-")),
			Domains:           jsii.Strings(host),
			Enabled:           jsii.Bool(true),
			Customizations:    &awscloudfront.CfnDistributionTenant_CustomizationsProperty{Certificate: &awscloudfront.CfnDistributionTenant_CertificateProperty{Arn: jsii.String(core.CertArn)}},
		})
	}
	tenant("ControlPlaneTenant", core.AppName+"."+core.BaseDomain)
	if props.DexEnabled {
		tenant("DexTenant", "dex."+core.BaseDomain)
	}
	if props.TelemetryEnabled {
		tenant("TelemetryTenant", TelemetryHostname(core))
	}

	// --- access logs, to CloudWatch, for static apps' Logs and Metrics tabs --
	logGroup := awslogs.NewLogGroup(stack, jsii.String("AccessLogs"), &awslogs.LogGroupProps{
		LogGroupName:  jsii.String("/cloudfront/" + name),
		Retention:     awslogs.RetentionDays_TWO_WEEKS,
		RemovalPolicy: awscdk.RemovalPolicy_DESTROY,
	})
	for i, d := range []awscloudfront.Distribution{staticDist, serverlessDist} {
		src := awslogs.NewCfnDeliverySource(stack, jsii.String(fmt.Sprintf("LogSource%d", i)), &awslogs.CfnDeliverySourceProps{
			Name:        jsii.String(fmt.Sprintf("%s-cdn-%d", name, i)),
			LogType:     jsii.String("ACCESS_LOGS"),
			ResourceArn: jsii.String(distributionArn(stack, d)),
		})
		dst := awslogs.NewCfnDeliveryDestination(stack, jsii.String(fmt.Sprintf("LogDest%d", i)), &awslogs.CfnDeliveryDestinationProps{
			Name:                   jsii.String(fmt.Sprintf("%s-cdn-%d", name, i)),
			DestinationResourceArn: logGroup.LogGroupArn(),
			OutputFormat:           jsii.String("json"),
		})
		delivery := awslogs.NewCfnDelivery(stack, jsii.String(fmt.Sprintf("LogDelivery%d", i)), &awslogs.CfnDeliveryProps{
			DeliverySourceName:     src.Name(),
			DeliveryDestinationArn: dst.AttrArn(),
			// Standard log field names; CloudWatch stamps @timestamp on
			// ingestion, which is what the Logs tab sorts by.
			RecordFields: jsii.Strings("date", "time", "x-host-header", "cs-method", "cs-uri-stem", "sc-status", "sc-bytes", "time-taken", "x-edge-result-type", "c-ip"),
		})
		delivery.AddDependency(src)
	}

	// --- outputs to SSM for the control plane ----------------------------------
	put := func(id, key, value string) {
		iconst.PutStringParam(stack, id, iconst.StringParamProps{Name: key, Value: value})
	}
	put("SsmSitesBucket", ssm.CdnSitesBucket(), *sites.BucketName())
	put("SsmKvs", ssm.CdnKeyValueStoreArn(), *kvs.KeyValueStoreArn())
	put("SsmConnectionGroup", ssm.CdnConnectionGroupID(), *group.AttrId())
	put("SsmRoutingEndpoint", ssm.CdnRoutingEndpoint(), *group.AttrRoutingEndpoint())
	put("SsmStaticDist", ssm.CdnDistribution("static"), *staticDist.DistributionId())
	put("SsmServerlessDist", ssm.CdnDistribution("serverless"), *serverlessDist.DistributionId())
	put("SsmContainerDist", ssm.CdnDistribution("container"), *containerDist.DistributionId())
	put("SsmCdnLogGroup", ssm.CdnLogGroup(), *logGroup.LogGroupName())
	put("SsmOriginSecret", ssm.CdnOriginSecretArn(), *originSecret.SecretArn())

	awscdk.NewCfnOutput(stack, jsii.String("RoutingEndpoint"), &awscdk.CfnOutputProps{
		Value:       group.AttrRoutingEndpoint(),
		Description: jsii.String("Point the wildcard CNAME *." + core.BaseDomain + " at this (a plain DNS record, no proxy)"),
	})
	awscdk.NewCfnOutput(stack, jsii.String("AlbOrigin"), &awscdk.CfnOutputProps{
		Value:       jsii.String("alb." + core.BaseDomain + " -> " + props.AlbDnsName),
		Description: jsii.String("Point alb." + core.BaseDomain + " at the load balancer (a plain CNAME); the edge reaches container apps through it"),
	})
	return &CdnStack{Stack: stack, SitesBucket: sites, KeyValueStoreArn: *kvs.KeyValueStoreArn(), ConnectionGroupID: *group.AttrId(),
		StaticDistributionID: *staticDist.DistributionId(), ServerlessDistributionID: *serverlessDist.DistributionId(), ContainerDistributionID: *containerDist.DistributionId(),
		LogGroupName: *logGroup.LogGroupName(), OriginSecretArn: *originSecret.SecretArn()}
}

func distributionArn(stack awscdk.Stack, d awscloudfront.Distribution) string {
	return "arn:aws:cloudfront::" + *stack.Account() + ":distribution/" + *d.DistributionId()
}

// edgeFunction is the CloudFront Function for one behavior kind:
//
//   - static: hostname -> entry; paused page, or the path rewritten to the
//     deployment's site prefix with spa / pages resolution.
//   - assets: the same for a serverless app's static assets prefix.
//   - server: paused page; otherwise x-forwarded-host for the app, since the
//     function URL origin needs its own Host.
//
// The store's entry per hostname is JSON: {r, a, m, ad, paused}.
func edgeFunction(kvs awscloudfront.KeyValueStore, kind string) string {
	return edgeFunctionSource(*kvs.KeyValueStoreArn(), kind)
}

func edgeFunctionSource(arn, kind string) string {
	return fmt.Sprintf(`import cf from 'cloudfront';
const kvs = cf.kvs('%s');
const KIND = '%s';
const PAUSED = {statusCode: 503, statusDescription: 'Paused', headers: {'content-type': {value: 'text/html; charset=utf-8'}, 'cache-control': {value: 'no-store'}, 'retry-after': {value: '600'}}, body: {encoding: 'text', data: '<!doctype html><meta charset=utf-8><title>Paused</title><style>body{font:16px/1.5 system-ui,sans-serif;margin:0;display:grid;place-items:center;min-height:100vh;background:#f4f5f7;color:#12151c}main{max-width:40ch;padding:32px;text-align:center}h1{font-size:20px;margin:0 0 8px}p{color:#5a6170;margin:0}</style><main><h1>This app is paused</h1><p>Its owner set it to zero instances. It comes back the moment they resume it.</p></main>'}};
const NOTFOUND = {statusCode: 404, statusDescription: 'Not Found', headers: {'content-type': {value: 'text/plain'}, 'cache-control': {value: 'no-store'}}, body: {encoding: 'text', data: 'no such app'}};
function hasExtension(p) { var i = p.lastIndexOf('/'); var seg = i >= 0 ? p.substring(i + 1) : p; return seg.indexOf('.') >= 0; }
async function handler(event) {
  var request = event.request;
  var host = (request.headers.host && request.headers.host.value || '').toLowerCase();
  var raw;
  try { raw = await kvs.get(host); } catch (e) { return NOTFOUND; }
  var entry;
  try { entry = JSON.parse(raw); } catch (e) { return NOTFOUND; }
  if (entry.paused) { return PAUSED; }
  var uri = request.uri;
  var decoded;
  try { decoded = decodeURIComponent(uri); } catch (e) { return NOTFOUND; }
  if (decoded.split('/').some(function(s) { return s === '.' || s === '..'; }) || decoded.indexOf('\\') >= 0) { return NOTFOUND; }
  var slug = entry.a.split('/')[0];
  var immutable = entry.v === 2 && /^\/(?:assets|_next\/static|_nuxt|_astro)\//.test(uri);
  async function isFile(path) {
    try { return (await kvs.get('f:' + entry.a + path)) === '1'; } catch (e) { return false; }
  }
  if (immutable) {
    try { immutable = (await kvs.get('f:' + slug + '/_immutable' + uri)) === '1'; } catch (e) { immutable = false; }
  }
  if (KIND === 'server') {
    request.headers['x-forwarded-host'] = {value: host};
    request.headers['x-airstrip-release'] = {value: entry.d || entry.a};
    if ((request.method === 'GET' || request.method === 'HEAD') && (immutable || await isFile(uri))) {
      cf.selectRequestOriginById('assets');
      request.uri = immutable ? '/' + slug + '/_immutable' + uri : '/' + entry.a + '/assets' + uri;
      return request;
    }
    var target = uri === '/_next/image' ? (entry.i || entry.s) : entry.s;
    if (!target || !entry.k) { return NOTFOUND; }
    cf.updateRequestOrigin({domainName: target});
    request.headers['x-origin-verify'] = {value: entry.k};
    return request;
  }
  if (immutable) { request.uri = '/' + slug + '/_immutable' + uri; return request; }
  if (KIND === 'assets') {
    request.uri = '/' + entry.a + '/assets' + uri;
    return request;
  }
  if (entry.m === 'spa') {
    if (entry.v === 2 ? !await isFile(uri) : !hasExtension(uri)) { uri = '/index.html'; }
  } else if (uri.endsWith('/')) { uri = uri + 'index.html'; }
  else if (!hasExtension(uri)) { uri = uri + '/index.html'; }
  request.uri = '/' + entry.a + '/site' + uri;
  return request;
}
`, arn, kind)
}

func notFoundPage(core config.CoreConfig) string {
	return `<!doctype html><meta charset=utf-8><title>Not found</title><style>body{font:16px/1.5 system-ui,sans-serif;margin:0;display:grid;place-items:center;min-height:100vh;background:#f4f5f7;color:#12151c}main{max-width:40ch;padding:32px;text-align:center}h1{font-size:20px;margin:0 0 8px}p{color:#5a6170;margin:0}</style><main><h1>There is nothing at this address</h1><p>The page may have moved, or the site has not published it. Powered by ` + core.ProductName + `.</p></main>`
}

func pausedPage(core config.CoreConfig) string {
	return `<!doctype html><meta charset=utf-8><title>Paused</title><style>body{font:16px/1.5 system-ui,sans-serif;margin:0;display:grid;place-items:center;min-height:100vh;background:#f4f5f7;color:#12151c}main{max-width:40ch;padding:32px;text-align:center}h1{font-size:20px;margin:0 0 8px}p{color:#5a6170;margin:0}</style><main><h1>This app is paused</h1><p>Its owner set it to zero instances on ` + core.ProductName + `. It comes back the moment they resume it.</p></main>`
}
