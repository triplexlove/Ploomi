package core

import (
	"cmp"
	"strings"
)

// PrimaryEntryResolver picks the service to open for a project: manual
// override -> frontend dev framework -> root path returns HTML -> lowest port.
type PrimaryEntryResolver struct {
	Rules ClassifierRules
}

func NewPrimaryEntryResolver(rules ClassifierRules) PrimaryEntryResolver {
	return PrimaryEntryResolver{Rules: rules}
}

// PrimaryServiceID returns the id of the primary service, or nil when there
// are no services. override may be nil.
func (r PrimaryEntryResolver) PrimaryServiceID(services []Service, override *PrimaryOverride) *ServiceID {
	if len(services) == 0 {
		return nil
	}

	// 1. Manual override: both the project-relative directory and the executable name must match.
	if override != nil {
		var matches []Service
		for _, service := range services {
			if service.RelativeDirectory == override.ServiceDirectory && service.ExecutableName == override.ExecutableName {
				matches = append(matches, service)
			}
		}
		if best := lowestPortFirst(matches); best != nil {
			id := best.ID
			return &id
		}
	}

	// 2. Frontend dev framework
	frontendNames := map[string]bool{}
	for _, framework := range r.Rules.Frameworks {
		if framework.IsFrontend {
			frontendNames[strings.ToLower(framework.Name)] = true
		}
	}
	var frontend []Service
	for _, service := range services {
		if service.Framework != nil && frontendNames[strings.ToLower(*service.Framework)] {
			frontend = append(frontend, service)
		}
	}
	if best := lowestPortFirst(frontend); best != nil {
		id := best.ID
		return &id
	}

	// 3. Root path returns HTML
	var html []Service
	for _, service := range services {
		if service.IsHTML {
			html = append(html, service)
		}
	}
	if best := lowestPortFirst(html); best != nil {
		id := best.ID
		return &id
	}

	// 4. Lowest port
	best := lowestPortFirst(services)
	if best == nil {
		return nil
	}
	id := best.ID
	return &id
}

// lowestPortFirst returns the service with the lowest port (lowest pid on a
// tie), or nil for an empty slice. The result aliases the input slice.
func lowestPortFirst(services []Service) *Service {
	if len(services) == 0 {
		return nil
	}
	best := &services[0]
	for i := 1; i < len(services); i++ {
		if comparePortThenPID(&services[i], best) < 0 {
			best = &services[i]
		}
	}
	return best
}

// comparePortThenPID orders by port, then by pid.
func comparePortThenPID(a, b *Service) int {
	if a.Port != b.Port {
		return cmp.Compare(a.Port, b.Port)
	}
	return cmp.Compare(a.PID, b.PID)
}
