package session

import (
	"path/filepath"
	"strings"

	"reasonix/desktop/internal/desktop/tabcore"
)

// session_planner_record.go — planner display 回合记录 upsert（tl2011 S2 迁移自根
// tabs_downgraded.go tabRecordSessionPlannerDisplayForTurn：函数体纯 session 域
// sidecar upsert，无 tab 状态触点；分层归属=域服务）。main 侧同名壳委托。

func RecordSessionPlannerDisplayForTurn(dir, sessionPath, turnID, userContent string, messages []tabcore.HistoryMessage) error {

	if strings.TrimSpace(sessionPath) == "" || strings.TrimSpace(userContent) == "" || len(messages) == 0 {

		return nil

	}

	key := filepath.Base(sessionPath)

	turn := PlannerDisplayTurn{

		TurnID: strings.TrimSpace(turnID),

		UserHash: MessageDisplayKey(userContent),

		Messages: tabcore.CloneHistoryMessages(messages),
	}

	return UpdateSessionPlannerDisplays(dir, false, func(m SessionPlannerDisplayMap) bool {

		if turn.TurnID != "" {

			for i := range m[key] {

				if m[key][i].TurnID == turn.TurnID {

					m[key][i] = turn

					return true

				}

			}

		}

		m[key] = append(m[key], turn)

		return true

	})

}
