package core

import "strings"

// OwnershipResolver decides who owns a service: orphan -> AI session ->
// terminal -> background process.
type OwnershipResolver struct {
	Processes ProcessInspecting
	Rules     ClassifierRules
	// ExtraAgentNames are additional AI agent process names from the config.
	ExtraAgentNames []string
}

func NewOwnershipResolver(processes ProcessInspecting, rules ClassifierRules, extraAgentNames []string) OwnershipResolver {
	return OwnershipResolver{Processes: processes, Rules: rules, ExtraAgentNames: extraAgentNames}
}

// Ownership returns the ownership of the process with the given pid.
func (r OwnershipResolver) Ownership(pid int) Ownership {
	root := r.Processes.Record(pid)
	if root == nil {
		return Ownership{Kind: OwnershipBackground}
	}
	if root.PPID == 1 {
		return Ownership{Kind: OwnershipOrphan}
	}

	agentNames := make(map[string]bool, len(r.Rules.AIAgentProcessNames)+len(r.ExtraAgentNames))
	for _, name := range r.Rules.AIAgentProcessNames {
		agentNames[strings.ToLower(name)] = true
	}
	for _, name := range r.ExtraAgentNames {
		normalized := strings.ToLower(trimWhitespaceAndNewlines(name))
		if normalized != "" {
			agentNames[normalized] = true
		}
	}

	sawTerminal := false
	currentPID := root.PPID
	depth := 0
	maxDepth := max(0, r.Rules.MaxAncestorLevels)

	for currentPID > 1 && depth < maxDepth {
		record := r.Processes.Record(currentPID)
		if record == nil {
			break
		}
		if agent := r.matchedAgent(record, agentNames); agent != "" {
			return Ownership{Kind: OwnershipAI, Agent: agent}
		}
		if record.HasControllingTerminal() {
			sawTerminal = true
		}
		if record.PPID == 1 || record.PPID == currentPID {
			break
		}
		currentPID = record.PPID
		depth++
	}

	if sawTerminal {
		return Ownership{Kind: OwnershipTerminal}
	}
	return Ownership{Kind: OwnershipBackground}
}

// matchedAgent returns the lower-cased name under which the record matches a
// known AI agent, or "".
func (r OwnershipResolver) matchedAgent(record *ProcessRecord, names map[string]bool) string {
	candidates := []string{strings.ToLower(record.Comm), strings.ToLower(record.ExecutableName())}
	if len(record.Arguments) > 0 && record.Arguments[0] != "" {
		candidates = append(candidates, strings.ToLower(lastPathComponent(record.Arguments[0])))
	}
	for _, candidate := range candidates {
		if candidate != "" && names[candidate] {
			return candidate
		}
	}
	return ""
}
