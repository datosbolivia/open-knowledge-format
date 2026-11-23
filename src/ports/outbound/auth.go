package outbound

import (
	"context"
	"strings"

	"github.com/datosbolivia/open-knowledge-format/src/domain"
)

// CustodianACLPort evaluates whether an authenticated subject is authorized to
// access a resource at a given AccessLayer (Authentication != Authorization).
type CustodianACLPort interface {
	Authorize(ctx context.Context, subjectID, resourceURI string, layer domain.AccessLayer) (role string, allowed bool, err error)
}

// StaticCustodianACL is an in-memory/config-backed CustodianACLPort allowlist.
type StaticCustodianACL struct {
	AllowedSubjects map[string]string // subjectID -> role
}

func (a *StaticCustodianACL) Authorize(_ context.Context, subjectID, _ string, _ domain.AccessLayer) (string, bool, error) {
	if a == nil || len(a.AllowedSubjects) == 0 {
		return "public", true, nil
	}
	sid := strings.TrimSpace(subjectID)
	if role, ok := a.AllowedSubjects[sid]; ok {
		return role, true, nil
	}
	if role, ok := a.AllowedSubjects["*"]; ok {
		return role, true, nil
	}
	return "", false, nil
}
