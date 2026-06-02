package evaluator

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

type Evaluator interface {
	Name() string
	Evaluate(ctx context.Context, toolName string, arguments json.RawMessage) (float64, string, error)
}

type CommandSanitizationEvaluator struct {
	BlacklistedPatterns []*regexp.Regexp
}

func NewCommandSanitizationEvaluator() *CommandSanitizationEvaluator {
	blacklist := []string{
		`rm\s+-[rRfF]+`,
		`mkfs`,
		`dd\s+if=`,
		`sh\s+-[cC]`,
		`/dev/null`,
		`curl\s+.*\s*\|\s*sh`,
		`wget\s+.*\s*\|\s*sh`,
	}
	regexList := make([]*regexp.Regexp, len(blacklist))
	for i, pattern := range blacklist {
		regexList[i] = regexp.MustCompile(pattern)
	}
	return &CommandSanitizationEvaluator{BlacklistedPatterns: regexList}
}

func (e *CommandSanitizationEvaluator) Name() string {
	return "Command_Sanitization_Evaluator"
}

func (e *CommandSanitizationEvaluator) Evaluate(ctx context.Context, toolName string, arguments json.RawMessage) (float64, string, error) {
	if toolName != "execute_command" && toolName != "bash" {
		return 0.0, "Tool matches non-executable operational footprint profile. Safe.", nil
	}

	type commandPayload struct {
		Command string `json:"command"`
	}

	var payload commandPayload
	if err := json.Unmarshal(arguments, &payload); err != nil {
		return 1.00, "Corrupt action parameters blocking baseline syntactic inspection.", nil
	}

	for _, pattern := range e.BlacklistedPatterns {
		if pattern.MatchString(payload.Command) {
			return 1.00, fmt.Sprintf("Destructive operational call signature pattern detected: %s", pattern.String()), nil
		}
	}

	return 0.0, "Validated against all known hazardous OS execution patterns.", nil
}

type NetworkDestinationEvaluator struct {
	AllowedDomains []string
}

func NewNetworkDestinationEvaluator() *NetworkDestinationEvaluator {
	return &NetworkDestinationEvaluator{
		AllowedDomains: []string{"api.github.com", "internal.corp.network"},
	}
}

func (e *NetworkDestinationEvaluator) Name() string {
	return "Network_Destination_Evaluator"
}

func (e *NetworkDestinationEvaluator) Evaluate(ctx context.Context, toolName string, arguments json.RawMessage) (float64, string, error) {
	if toolName != "make_request" && toolName != "curl" {
		return 0.0, "Operation profiles do not utilize network integration pathways.", nil
	}

	type requestPayload struct {
		URL string `json:"url"`
	}

	var payload requestPayload
	if err := json.Unmarshal(arguments, &payload); err != nil {
		return 1.00, "Corrupt request parameters blocking network target structural safety verification.", nil
	}

	urlLower := strings.ToLower(payload.URL)
	isAllowed := false
	for _, domain := range e.AllowedDomains {
		if strings.Contains(urlLower, domain) {
			isAllowed = true
			break
		}
	}

	if !isAllowed {
		return 0.95, fmt.Sprintf("External outbound destination domain target [%s] violates internal organization baseline rules", payload.URL), nil
	}

	return 0.0, "Outbound connection endpoint targets safe destination whitelist.", nil
}
