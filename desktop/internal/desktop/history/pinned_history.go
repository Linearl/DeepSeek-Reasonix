package history

import (
	"reasonix/internal/provider"
)

// 迁移自根（tl2013 波2，置顶修订角色归一族）；分层归属=域服务。

func PersistedUserRole(role provider.Role, pinnedRevision bool) provider.Role {
	if pinnedRevision && role == provider.RoleUser {
		return ""
	}
	return role
}
