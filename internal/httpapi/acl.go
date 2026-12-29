package httpapi

import (
	"github.com/google/uuid"

	"superwork/internal/authz"
)

// driveVisible applies archive visibility rules:
// tenant = any tenant member; dept = members of owner_dept (or explicit grants);
// private = creator + explicit grants; space = members of the space (legacy default).
func driveVisible(scope *authz.Scope, visibility string, ownerDept, createdBy *uuid.UUID, spaceID uuid.UUID, resourceType string, resourceID uuid.UUID) bool {
	if scope == nil {
		return false
	}
	if scope.IsTenantAdmin {
		return true
	}
	if createdBy != nil && *createdBy == scope.UserID {
		return true
	}
	for _, g := range scope.GrantedByType[resourceType] {
		if g == resourceID {
			return true
		}
	}
	switch visibility {
	case "tenant":
		return true
	case "dept":
		if ownerDept != nil {
			for _, did := range scope.DeptIDs {
				if did == *ownerDept {
					return true
				}
			}
		}
		return false
	case "private":
		return false
	default: // "space"
		for _, sid := range scope.SpaceIDs {
			if sid == spaceID {
				return true
			}
		}
		return false
	}
}
