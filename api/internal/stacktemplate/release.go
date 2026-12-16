package stacktemplate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// Each release owns its queue, tag table and event mapping until retention
// expires. No queue consumer points at mutable $LATEST.
func ReleaseResources(s Spec, release string, bind bool) (string, error) {
	resources, _ := renderServerless(s)
	table := resources["TagTable"].(map[string]any)
	table["Properties"].(map[string]any)["TableName"] = ReleaseTable(s.Platform, s.AppSlug, release)
	queue := resources["RevalidationQueue"].(map[string]any)
	qp := queue["Properties"].(map[string]any)
	qp["QueueName"] = ReleaseQueue(s.Platform, s.AppSlug, release)
	qp["VisibilityTimeout"] = 180
	qp["MessageRetentionPeriod"] = 86400
	qp["RedrivePolicy"] = map[string]any{"deadLetterTargetArn": ref("DeadLetterQueue", "Arn"), "maxReceiveCount": 5}
	out := map[string]any{"TagTable": table, "RevalidationQueue": queue, "DeadLetterQueue": map[string]any{"Type": "AWS::SQS::Queue", "Properties": map[string]any{"QueueName": ReleaseQueue(s.Platform, s.AppSlug, release+"-dlq"), "FifoQueue": true, "MessageRetentionPeriod": 1209600}}}
	if bind {
		out["Source"] = map[string]any{"Type": "AWS::Lambda::EventSourceMapping", "Properties": map[string]any{"EventSourceArn": ref("RevalidationQueue", "Arn"), "FunctionName": fmt.Sprintf("arn:aws:lambda:%s:%s:function:%s:%s", s.Region, s.AccountID, functionName(s.Platform, s.ResourceSlug(), "revalidation"), release), "BatchSize": 5, "FunctionResponseTypes": []string{"ReportBatchItemFailures"}}}
	}
	raw, err := json.Marshal(map[string]any{"AWSTemplateFormatVersion": "2010-09-09", "Resources": out, "Outputs": map[string]any{"Bound": map[string]any{"Value": fmt.Sprint(bind)}}})
	return string(raw), err
}
func ReleaseTable(platform, slug, release string) string {
	return platform + "-app-" + slug + "-tags-" + release
}
func ReleaseQueue(platform, slug, release string) string {
	hash := sha256.Sum256([]byte(release))
	sum := hex.EncodeToString(hash[:])
	return platform + "-app-" + slug + "-" + sum[:20] + ".fifo"
}
