package admin

import (
	"testing"

	"hotgo/internal/consts"
	"hotgo/internal/model/entity"
	"hotgo/internal/model/input/adminin"
)

func TestOnlyEnabledNoticesProducePushMessages(t *testing.T) {
	for _, kind := range []int64{consts.NoticeTypeNotify, consts.NoticeTypeNotice, consts.NoticeTypeLetter, 0} {
		for _, status := range []int{consts.StatusEnabled, consts.StatusDisable} {
			input := &adminin.NoticeEditInp{AdminNotice: entity.AdminNotice{Type: kind, Status: status}}
			push := noticePushResponse(input)
			if kind == 0 || status != consts.StatusEnabled {
				if push != nil {
					t.Errorf("type %d status %d produced a notification", kind, status)
				}
			} else if push == nil || push.Event != "notice" || push.Data != input {
				t.Errorf("enabled type %d did not produce its notice", kind)
			}
		}
	}
}
