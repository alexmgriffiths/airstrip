package stacktemplate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

// ResourceSlug separates replaceable compute from permanent tenant identity.
// Hash long names to stay inside Lambda/IAM/Scheduler name limits.
func ResourceSlug(slug, generation string) string {
	if generation == "" {
		return slug
	}
	h := sha256.Sum256([]byte(slug + "/" + generation))
	return "g" + hex.EncodeToString(h[:])[:20]
}
func (s Spec) ResourceSlug() string { return ResourceSlug(s.AppSlug, s.Generation) }

// Candidate renders isolated compute. Its private host rule associates the
// target group with the ALB for ECS health checks without changing live routing.
// Shared storage and production schedules belong to the stable root stack.
func Candidate(s Spec, priority int) (string, error) {
	if s.Generation == "" {
		return "", fmt.Errorf("candidate generation is required")
	}
	raw, err := Render(s)
	if err != nil {
		return "", err
	}
	var t map[string]any
	if err = json.Unmarshal([]byte(raw), &t); err != nil {
		return "", err
	}
	resources := t["Resources"].(map[string]any)
	delete(resources, "Bucket")
	for key, r := range resources {
		kind := r.(map[string]any)["Type"]
		if (kind == "AWS::Scheduler::Schedule" && key != "WarmerSchedule") || key == "JobRole" {
			delete(resources, key)
		}
	}
	if r, ok := resources["ListenerRule"].(map[string]any); ok {
		p := r["Properties"].(map[string]any)
		p["Priority"] = priority
		p["Conditions"] = []any{map[string]any{"Field": "host-header", "HostHeaderConfig": map[string]any{"Values": []string{s.ResourceSlug() + ".candidate.invalid"}}}}
		// Keep authentication actions: the candidate hostname is not a security
		// boundary, and ECS target health does not need to bypass app sign-in.
	}
	outs := t["Outputs"].(map[string]any)
	if s.Runtime.OrDefault() == "container" {
		for k, v := range map[string]any{"TaskDefinitionArn": ref("TaskDefinition", ""), "TaskRoleArn": ref("TaskRole", "Arn"), "ExecutionRoleArn": ref("ExecutionRole", "Arn"), "SecurityGroupId": ref("SecurityGroup", "GroupId")} {
			outs[k] = map[string]any{"Value": v}
		}
	}
	b, err := json.Marshal(t)
	return string(b), err
}

// Shared renders the stable data/routing/scheduler stack from an already healthy
// candidate's outputs. References are physical ARNs, never ownership transfers.
func Shared(s Spec, outputs map[string]string, previous string, preserve bool) (string, error) {
	s.Generation = ""
	raw, err := Render(s)
	if err != nil {
		return "", err
	}
	var full map[string]any
	if err = json.Unmarshal([]byte(raw), &full); err != nil {
		return "", err
	}
	shared := map[string]any{}
	if previous != "" {
		var old map[string]any
		if err = json.Unmarshal([]byte(previous), &old); err != nil {
			return "", err
		}
		if r, ok := old["Resources"].(map[string]any); ok {
			if preserve {
				shared = r
			} else if bucket, ok := r["Bucket"]; ok {
				shared["Bucket"] = bucket
			}
		}
	}
	// Replace production schedules as a set; deleted jobs must not keep running.
	for k, r := range shared {
		if r.(map[string]any)["Type"] == "AWS::Scheduler::Schedule" || k == "JobRole" {
			delete(shared, k)
		}
	}
	for k, r := range full["Resources"].(map[string]any) {
		kind := r.(map[string]any)["Type"]
		if k != "Bucket" && k != "ListenerRule" && k != "JobRole" && kind != "AWS::Scheduler::Schedule" {
			continue
		}
		if k == "ListenerRule" && outputs["TargetGroupArn"] == "" {
			continue
		}
		if (k == "JobRole" || strings.HasPrefix(k, "Job")) && outputs["TaskDefinitionArn"] == "" {
			continue
		}
		if kind == "AWS::Scheduler::Schedule" && !strings.HasPrefix(k, "Job") {
			continue
		} // warmer managed after alias publication
		shared[k] = r
	}
	replacements := map[string]string{
		"TargetGroup": outputs["TargetGroupArn"], "TaskDefinition": outputs["TaskDefinitionArn"],
		"TaskRole.Arn": outputs["TaskRoleArn"], "ExecutionRole.Arn": outputs["ExecutionRoleArn"], "SecurityGroup.GroupId": outputs["SecurityGroupId"],
	}
	var replace func(any) any
	replace = func(v any) any {
		switch x := v.(type) {
		case map[string]any:
			if r, ok := x["Ref"].(string); ok {
				if value := replacements[r]; value != "" {
					return value
				}
			}
			if r, ok := x["Fn::GetAtt"].([]any); ok && len(r) == 2 {
				if value := replacements[fmt.Sprint(r[0])+"."+fmt.Sprint(r[1])]; value != "" {
					return value
				}
			}
			for k, v := range x {
				x[k] = replace(v)
			}
		case []any:
			for i, v := range x {
				x[i] = replace(v)
			}
		case string:
			old := fmt.Sprintf("arn:aws:ecs:%s:%s:task-definition/%s-app-%s:*", s.Region, s.AccountID, s.Platform, s.AppSlug)
			if x == old && outputs["TaskDefinitionArn"] != "" {
				return outputs["TaskDefinitionArn"]
			}
		}
		return v
	}
	// Only publication resources get external references. Preserved old compute
	// keeps its original references so it remains usable if publication fails.
	for k, r := range shared {
		kind := r.(map[string]any)["Type"]
		if k == "ListenerRule" || k == "JobRole" || kind == "AWS::Scheduler::Schedule" {
			shared[k] = replace(r)
		}
	}
	if len(shared) == 0 {
		// CloudFormation needs at least one resource; this inexpensive marker also
		// anchors the stack independently of compute/runtime changes.
		shared["Anchor"] = map[string]any{"Type": "AWS::SSM::Parameter", "Properties": map[string]any{"Name": s.SSMParamPrefix + "/_resource_anchor", "Type": "String", "Value": "managed"}}
	}
	b, err := json.Marshal(map[string]any{"AWSTemplateFormatVersion": "2010-09-09", "Resources": shared})
	return string(b), err
}

// PrepareData adds stable storage before candidate code can use it, retaining
// every existing serving resource and schedule unchanged.
func PrepareData(s Spec, previous string) (string, error) {
	data, err := Shared(s, nil, "", false)
	if err != nil {
		return "", err
	}
	var prior, fresh map[string]any
	if err = json.Unmarshal([]byte(previous), &prior); err != nil {
		return "", err
	}
	if err = json.Unmarshal([]byte(data), &fresh); err != nil {
		return "", err
	}
	resources := prior["Resources"].(map[string]any)
	if bucket, ok := fresh["Resources"].(map[string]any)["Bucket"]; ok && resources["Bucket"] == nil {
		resources["Bucket"] = bucket
	}
	raw, err := json.Marshal(prior)
	return string(raw), err
}

func RemoveSharedStorage(s Spec, raw string) (string, error) {
	var template map[string]any
	if err := json.Unmarshal([]byte(raw), &template); err != nil {
		return "", err
	}
	resources := template["Resources"].(map[string]any)
	delete(resources, "Bucket")
	if len(resources) == 0 {
		resources["Anchor"] = map[string]any{"Type": "AWS::SSM::Parameter", "Properties": map[string]any{"Name": s.SSMParamPrefix + "/_resource_anchor", "Type": "String", "Value": "managed"}}
	}
	result, err := json.Marshal(template)
	return string(result), err
}
