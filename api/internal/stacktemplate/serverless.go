package stacktemplate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"airstrip/api/internal/domain"
)

// Serverless is the part of a Spec only a serverless app has: where its
// zipped functions are and what the adapter needs around them.
type Serverless struct {
	// SitesBucket holds the artifacts; ArtifactKey is the deployment's
	// prefix under it ({slug}/{sha}). The functions are zips under
	// {ArtifactKey}/functions/.
	SitesBucket string
	ArtifactKey string
	// Adapter is opennext or nitro; it decides which functions exist.
	Adapter string
	// OriginSecretArn is retained for legacy configuration compatibility.
	OriginSecretArn string
	// ReservedConcurrency caps how many copies of the server function run
	// at once (the bound on cost and on the pooler's load); Warmer keeps
	// one copy warm (the reliable tier).
	ReservedConcurrency int
	Warmer              bool
	// ConfigVersion changes whenever the app's variables do; the functions
	// re-read SSM at cold start, and a changed value restarts them.
	ConfigVersion string
}

// serverlessMemory is the smallest memory the server function gets: Next.js
// wants at least a gigabyte to render without swapping to disk.
const serverlessMemory = 1024

// functionName is the app's function of one kind.
func functionName(platform, slug, kind string) string {
	return platform + "-app-" + slug + "-" + kind
}

// renderServerless is the template for a serverless app: the functions
// the adapter produced, their URL, role, log groups and security group,
// and for OpenNext the queue, table and cache prefix its ISR needs. The
// deploy does not update this stack: it swaps the function code directly
// and re-renders here only when the shape changes.
func renderServerless(s Spec) (map[string]any, map[string]any) {
	sl := s.Serverless
	tags := []map[string]string{
		{"Key": "platform", "Value": s.Platform},
		{"Key": "stage", "Value": s.Stage},
		{"Key": "app", "Value": s.AppSlug},
	}
	roleName := s.Platform + "-app-" + s.ResourceSlug()
	server := functionName(s.Platform, s.ResourceSlug(), "server")
	image := functionName(s.Platform, s.ResourceSlug(), "image")
	reval := functionName(s.Platform, s.ResourceSlug(), "revalidation")
	warmer := functionName(s.Platform, s.ResourceSlug(), "warmer")
	queueName := roleName + "-revalidation.fifo"
	tableName := roleName + "-tags"
	cachePrefix := s.AppSlug + "/cache"
	bucket := BucketName(s.Platform, s.AppSlug, s.AccountID)
	sitesArn := "arn:aws:s3:::" + sl.SitesBucket

	env := map[string]string{
		s.EnvPrefix() + "_APP":       s.AppSlug,
		s.EnvPrefix() + "_URL":       "https://" + s.Hostname,
		"NODE_ENV":                   "production",
		"NODE_OPTIONS":               "--import /var/task/platform-init.mjs",
		"PLATFORM_SSM_PREFIX":        runtimeParamPrefix(s),
		"PLATFORM_ORIGIN_SECRET_ARN": "",
		"PLATFORM_CONFIG_VERSION":    sl.ConfigVersion,
	}
	if sl.Adapter == "opennext" {
		env["CACHE_BUCKET_NAME"] = sl.SitesBucket
		env["CACHE_BUCKET_KEY_PREFIX"] = cachePrefix
		env["CACHE_BUCKET_REGION"] = s.Region
		env["CACHE_DYNAMO_TABLE"] = tableName
		env["REVALIDATION_QUEUE_REGION"] = s.Region
	}
	if s.CABundlePath != "" {
		env["NODE_EXTRA_CA_CERTS"] = s.CABundlePath
		env["PGSSLROOTCERT"] = s.CABundlePath
	}
	if s.HasStorage {
		env["S3_BUCKET"] = bucket
		env["S3_REGION"] = s.Region
	}
	envRef := map[string]any{}
	for k, v := range env {
		envRef[k] = v
	}
	if sl.Adapter == "opennext" {
		envRef["REVALIDATION_QUEUE_URL"] = ref("RevalidationQueue", "")
	}

	logGroup := func(kind string) map[string]any {
		return map[string]any{
			"Type": "AWS::Logs::LogGroup",
			"Properties": map[string]any{
				"LogGroupName":    "/aws/lambda/" + functionName(s.Platform, s.ResourceSlug(), kind),
				"RetentionInDays": s.LogRetentionDay,
				"Tags":            tags,
			},
		}
	}
	fn := func(name, kind, zip string, memory, timeout int, extra map[string]any) map[string]any {
		props := map[string]any{
			"FunctionName":  name,
			"Runtime":       "nodejs22.x",
			"Handler":       "platform.handler",
			"Architectures": []string{"x86_64"},
			"MemorySize":    memory,
			"Timeout":       timeout,
			"Role":          ref("FunctionRole", "Arn"),
			"Code":          map[string]any{"S3Bucket": sl.SitesBucket, "S3Key": sl.ArtifactKey + "/functions/" + zip},
			"LoggingConfig": map[string]any{"LogGroup": "/aws/lambda/" + name},
			"Tags":          tags,
		}
		for k, v := range extra {
			props[k] = v
		}
		return map[string]any{"Type": "AWS::Lambda::Function", "DependsOn": []string{"LogGroup" + kind, "FunctionRole"}, "Properties": props}
	}
	url := func(target, mode string) map[string]any {
		return map[string]any{
			"Type":       "AWS::Lambda::Url",
			"Properties": map[string]any{"TargetFunctionArn": ref(target, "Arn"), "AuthType": "NONE", "InvokeMode": mode},
		}
	}
	urlPermission := func(target string) map[string]any {
		return map[string]any{
			"Type": "AWS::Lambda::Permission",
			"Properties": map[string]any{
				"Action":              "lambda:InvokeFunctionUrl",
				"FunctionName":        ref(target, ""),
				"Principal":           "*",
				"FunctionUrlAuthType": "NONE",
			},
		}
	}

	memory := s.MemoryMB
	if memory < serverlessMemory {
		memory = serverlessMemory
	}
	serverProps := map[string]any{
		"Environment": map[string]any{"Variables": envRef},
		"VpcConfig": map[string]any{
			"SecurityGroupIds": []any{ref("SecurityGroup", "GroupId")},
			"SubnetIds":        s.SubnetIDs,
		},
	}
	if sl.ReservedConcurrency > 0 {
		serverProps["ReservedConcurrentExecutions"] = sl.ReservedConcurrency
	}

	resources := map[string]any{
		"LogGroupServer": logGroup("server"),
		"SecurityGroup": map[string]any{
			"Type": "AWS::EC2::SecurityGroup",
			"Properties": map[string]any{
				"GroupDescription": s.Platform + " app " + s.AppSlug + " (serverless)",
				"VpcId":            s.VpcID,
				"SecurityGroupEgress": []map[string]any{{
					"IpProtocol": "-1", "CidrIp": "0.0.0.0/0", "Description": "egress via NAT",
				}},
				"Tags": tags,
			},
		},
		"FunctionRole": map[string]any{
			"Type": "AWS::IAM::Role",
			"Properties": map[string]any{
				"RoleName": roleName + "-fn",
				"AssumeRolePolicyDocument": map[string]any{
					"Version": "2012-10-17",
					"Statement": []map[string]any{{
						"Effect":    "Allow",
						"Principal": map[string]any{"Service": "lambda.amazonaws.com"},
						"Action":    "sts:AssumeRole",
					}},
				},
				"ManagedPolicyArns": []string{"arn:aws:iam::aws:policy/service-role/AWSLambdaVPCAccessExecutionRole"},
				"Policies":          functionPolicies(s, sitesArn, cachePrefix, queueName, tableName, bucket, roleName),
				"Tags":              tags,
			},
		},
		"ServerFunction":         fn(server, "Server", "server.zip", memory, 30, serverProps),
		"ServerUrl":              url("ServerFunction", "RESPONSE_STREAM"),
		"ServerUrlPermission":    urlPermission("ServerFunction"),
		"ServerInvokePermission": urlInvokePermission("ServerFunction"),
	}

	if sl.Adapter == "opennext" {
		resources["LogGroupImage"] = logGroup("image")
		resources["ImageFunction"] = fn(image, "Image", "image.zip", 1536, 25, map[string]any{
			"ReservedConcurrentExecutions": 2,
			"Environment": map[string]any{"Variables": map[string]any{
				"BUCKET_NAME":                sl.SitesBucket,
				"BUCKET_KEY_PREFIX":          sl.ArtifactKey + "/assets",
				"PLATFORM_ORIGIN_SECRET_ARN": "",
				"NODE_OPTIONS":               "--import /var/task/platform-init.mjs",
				"PLATFORM_SSM_PREFIX":        runtimeParamPrefix(s),
			}},
		})
		resources["ImageUrl"] = url("ImageFunction", "RESPONSE_STREAM")
		resources["ImageUrlPermission"] = urlPermission("ImageFunction")
		resources["ImageInvokePermission"] = urlInvokePermission("ImageFunction")
		resources["LogGroupRevalidation"] = logGroup("revalidation")
		resources["RevalidationQueue"] = map[string]any{
			"Type": "AWS::SQS::Queue",
			"Properties": map[string]any{
				"QueueName":                     queueName,
				"FifoQueue":                     true,
				"ContentBasedDeduplication":     true,
				"ReceiveMessageWaitTimeSeconds": 20,
				"Tags":                          tags,
			},
		}
		// The revalidation function also loads the build's ISR tags into
		// the table when the control plane asks (the seed), so it knows
		// the table.
		resources["RevalidationFunction"] = fn(reval, "Revalidation", "revalidation.zip", 256, 30, map[string]any{
			"ReservedConcurrentExecutions": 2,
			"Environment": map[string]any{"Variables": map[string]any{
				"PLATFORM_ORIGIN_SECRET_ARN": "", "PLATFORM_SSM_PREFIX": "", "NODE_OPTIONS": "--import /var/task/platform-init.mjs",
				"CACHE_DYNAMO_TABLE": tableName, "CACHE_BUCKET_REGION": s.Region,
			}},
		})
		resources["RevalidationSource"] = map[string]any{
			"Type": "AWS::Lambda::EventSourceMapping",
			"Properties": map[string]any{
				"EventSourceArn": ref("RevalidationQueue", "Arn"),
				"FunctionName":   ref("RevalidationFunction", ""),
				"BatchSize":      5,
				"Enabled":        false,
			},
		}
		resources["TagTable"] = map[string]any{
			"Type": "AWS::DynamoDB::Table",
			"Properties": map[string]any{
				"TableName":   tableName,
				"BillingMode": "PAY_PER_REQUEST",
				"AttributeDefinitions": []map[string]string{
					{"AttributeName": "tag", "AttributeType": "S"},
					{"AttributeName": "path", "AttributeType": "S"},
					{"AttributeName": "revalidatedAt", "AttributeType": "N"},
				},
				"KeySchema": []map[string]string{{"AttributeName": "tag", "KeyType": "HASH"}, {"AttributeName": "path", "KeyType": "RANGE"}},
				"GlobalSecondaryIndexes": []map[string]any{{
					"IndexName":  "revalidate",
					"KeySchema":  []map[string]string{{"AttributeName": "path", "KeyType": "HASH"}, {"AttributeName": "revalidatedAt", "KeyType": "RANGE"}},
					"Projection": map[string]string{"ProjectionType": "ALL"},
				}},
				"Tags": tags,
			},
		}
	}

	if sl.Warmer {
		// The platform's own warmer (builder/serverless/platform-warmer.mjs),
		// packaged by every serverless build whatever the adapter: it
		// invokes the server function CONCURRENCY times every five minutes.
		resources["LogGroupWarmer"] = logGroup("warmer")
		resources["WarmerFunction"] = fn(warmer, "Warmer", "warmer.zip", 128, 60, map[string]any{
			"ReservedConcurrentExecutions": 1,
			"Environment":                  map[string]any{"Variables": map[string]any{"FUNCTION_NAME": server, "CONCURRENCY": "1", "PLATFORM_ORIGIN_SECRET_ARN": "", "PLATFORM_SSM_PREFIX": "", "NODE_OPTIONS": "--import /var/task/platform-init.mjs"}},
		})
		resources["WarmerRole"] = map[string]any{
			"Type": "AWS::IAM::Role",
			"Properties": map[string]any{
				"RoleName": roleName + "-warmer",
				"AssumeRolePolicyDocument": map[string]any{
					"Version": "2012-10-17",
					"Statement": []map[string]any{{
						"Effect":    "Allow",
						"Principal": map[string]any{"Service": "scheduler.amazonaws.com"},
						"Action":    "sts:AssumeRole",
						"Condition": map[string]any{"StringEquals": map[string]any{"aws:SourceAccount": s.AccountID}},
					}},
				},
				"Policies": []map[string]any{{
					"PolicyName": "invoke-warmer",
					"PolicyDocument": map[string]any{
						"Version":   "2012-10-17",
						"Statement": []map[string]any{{"Effect": "Allow", "Action": []string{"lambda:InvokeFunction", "lambda:GetFunctionUrlConfig"}, "Resource": fmt.Sprintf("arn:aws:lambda:%s:%s:function:%s:*", s.Region, s.AccountID, warmer)}},
					},
				}},
				"Tags": tags,
			},
		}
		resources["WarmerSchedule"] = map[string]any{
			"Type": "AWS::Scheduler::Schedule",
			"Properties": map[string]any{
				"Name":               roleName + "-warmer",
				"Description":        fmt.Sprintf("%s keeps app %s warm", s.Platform, s.AppSlug),
				"ScheduleExpression": "rate(5 minutes)",
				"FlexibleTimeWindow": map[string]any{"Mode": "OFF"},
				"State":              "DISABLED",
				"Target":             map[string]any{"Arn": ref("WarmerFunction", "Arn"), "RoleArn": ref("WarmerRole", "Arn")},
			},
		}
	}

	if s.HasStorage {
		resources["Bucket"] = storageBucket(s, bucket, tags)
	}
	if s.HasDatabase && s.DbSgID != "" {
		resources["DbIngress"] = map[string]any{
			"Type": "AWS::EC2::SecurityGroupIngress",
			"Properties": map[string]any{
				"GroupId":               s.DbSgID,
				"IpProtocol":            "tcp",
				"FromPort":              5432,
				"ToPort":                5432,
				"SourceSecurityGroupId": ref("SecurityGroup", "GroupId"),
				"Description":           "from app " + s.AppSlug,
			},
		}
	}

	outputs := map[string]any{
		"ServerUrl":          map[string]any{"Value": ref("ServerUrl", "FunctionUrl")},
		"ServerFunctionName": map[string]any{"Value": ref("ServerFunction", "")},
		"SecurityGroupId":    map[string]any{"Value": ref("SecurityGroup", "GroupId")},
		"Url":                map[string]any{"Value": "https://" + s.Hostname},
	}
	if sl.Adapter == "opennext" {
		outputs["ImageUrl"] = map[string]any{"Value": ref("ImageUrl", "FunctionUrl")}
	}
	return resources, outputs
}

// functionPolicies is what the app's functions may do: read their own
// SSM prefix and the origin secret, use their ISR cache prefix, queue and
// table, and (with storage) their bucket. Nothing else.
func functionPolicies(s Spec, sitesArn, cachePrefix, queueName, tableName, bucket, roleName string) []map[string]any {
	statements := []map[string]any{
		{"Effect": "Allow", "Action": []string{"ssm:GetParametersByPath", "ssm:GetParameters", "ssm:GetParameter"}, "Resource": []string{
			fmt.Sprintf("arn:aws:ssm:%s:%s:parameter%s", s.Region, s.AccountID, s.SSMParamPrefix),
			fmt.Sprintf("arn:aws:ssm:%s:%s:parameter%s/*", s.Region, s.AccountID, s.SSMParamPrefix),
		}},
		{"Effect": "Allow", "Action": []string{"s3:GetObject", "s3:PutObject", "s3:DeleteObject"}, "Resource": sitesArn + "/" + cachePrefix + "/*"},
		{"Effect": "Allow", "Action": []string{"s3:ListBucket"}, "Resource": sitesArn, "Condition": map[string]any{"StringLike": map[string]any{"s3:prefix": []string{cachePrefix + "/*", s.AppSlug + "/*"}}}},
		// The image function reads the deployment's assets.
		{"Effect": "Allow", "Action": []string{"s3:GetObject"}, "Resource": sitesArn + "/" + s.AppSlug + "/*"},
		{"Effect": "Allow", "Action": []string{"sqs:SendMessage", "sqs:ReceiveMessage", "sqs:DeleteMessage", "sqs:GetQueueAttributes"}, "Resource": fmt.Sprintf("arn:aws:sqs:%s:%s:%s", s.Region, s.AccountID, s.Platform+"-app-"+s.AppSlug+"-*.fifo")},
		{"Effect": "Allow", "Action": []string{"dynamodb:GetItem", "dynamodb:PutItem", "dynamodb:Query", "dynamodb:BatchWriteItem", "dynamodb:BatchGetItem", "dynamodb:DeleteItem", "dynamodb:Scan"}, "Resource": []string{
			fmt.Sprintf("arn:aws:dynamodb:%s:%s:table/%s", s.Region, s.AccountID, s.Platform+"-app-"+s.AppSlug+"-tags*"),
			fmt.Sprintf("arn:aws:dynamodb:%s:%s:table/%s/index/*", s.Region, s.AccountID, s.Platform+"-app-"+s.AppSlug+"-tags*"),
		}},
		// The warmer invokes the server function.
		{"Effect": "Allow", "Action": []string{"lambda:InvokeFunction", "lambda:GetFunctionUrlConfig"}, "Resource": fmt.Sprintf("arn:aws:lambda:%s:%s:function:%s-*", s.Region, s.AccountID, roleName)},
	}

	if s.HasStorage {
		statements = append(statements,
			map[string]any{"Effect": "Allow", "Action": []string{"s3:ListBucket", "s3:GetBucketLocation"}, "Resource": "arn:aws:s3:::" + bucket},
			map[string]any{"Effect": "Allow", "Action": []string{"s3:GetObject", "s3:PutObject", "s3:DeleteObject", "s3:AbortMultipartUpload"}, "Resource": "arn:aws:s3:::" + bucket + "/*"},
		)
	}
	return []map[string]any{{
		"PolicyName":     "app-functions",
		"PolicyDocument": map[string]any{"Version": "2012-10-17", "Statement": statements},
	}}
}

// storageBucket is the app's private bucket, the same on every runtime.
func storageBucket(s Spec, bucket string, tags []map[string]string) map[string]any {
	props := map[string]any{
		"BucketName": bucket,
		"PublicAccessBlockConfiguration": map[string]bool{
			"BlockPublicAcls": true, "BlockPublicPolicy": true, "IgnorePublicAcls": true, "RestrictPublicBuckets": true,
		},
		"OwnershipControls": map[string]any{"Rules": []map[string]string{{"ObjectOwnership": "BucketOwnerEnforced"}}},
		"BucketEncryption": map[string]any{"ServerSideEncryptionConfiguration": []map[string]any{{
			"ServerSideEncryptionByDefault": map[string]string{"SSEAlgorithm": "AES256"},
		}}},
		"Tags": tags,
	}
	if s.ConsoleOrigin != "" {
		props["CorsConfiguration"] = map[string]any{"CorsRules": []map[string]any{{
			"AllowedOrigins": []string{s.ConsoleOrigin},
			"AllowedMethods": []string{"GET", "PUT", "HEAD"},
			"AllowedHeaders": []string{"*"},
			"ExposedHeaders": []string{"ETag"},
			"MaxAge":         3000,
		}}}
	}
	props["VersioningConfiguration"] = map[string]string{"Status": "Enabled"}
	expire := map[string]any{
		"Id": "expire", "Status": "Enabled",
		"NoncurrentVersionExpiration":    map[string]int{"NoncurrentDays": 30},
		"AbortIncompleteMultipartUpload": map[string]int{"DaysAfterInitiation": 7},
	}
	if s.StorageRetention > 0 {
		expire["ExpirationInDays"] = s.StorageRetention
	}
	props["LifecycleConfiguration"] = map[string]any{"Rules": []map[string]any{expire}}
	return map[string]any{"Type": "AWS::S3::Bucket", "DeletionPolicy": "Retain", "UpdateReplacePolicy": "Retain", "Properties": props}
}

// ShapeHash identifies everything about a stack except the code or image
// it runs. A deployment whose shape hash matches the app's last stack
// operation changes the image or code directly; anything else goes
// through CloudFormation.
func ShapeHash(s Spec) string {
	s.Generation = ""
	s.ImageURI = "shape"
	s.RuntimeParamPrefix = ""
	s.Serverless.ArtifactKey = "shape"
	s.Serverless.ConfigVersion = "shape"
	tmpl, err := Render(s)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256([]byte(tmpl))
	return hex.EncodeToString(sum[:])
}

// NeedsStack reports whether a runtime has a per-app stack at all. A
// static site is files and a pointer; there is nothing to render.
func NeedsStack(rt domain.Runtime) bool { return rt.OrDefault() != domain.RuntimeStatic }

// marshal is json.MarshalIndent for tests that inspect a rendered part.
func marshal(v any) string {
	b, _ := json.MarshalIndent(v, "", "  ")
	return string(b)
}

func urlInvokePermission(target string) map[string]any {
	return map[string]any{"Type": "AWS::Lambda::Permission", "Properties": map[string]any{
		"Action": "lambda:InvokeFunction", "FunctionName": ref(target, ""), "Principal": "*", "InvokedViaFunctionUrl": true,
	}}
}
