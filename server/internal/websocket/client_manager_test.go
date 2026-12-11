package websocket

import (
	"testing"

	"hotgo/internal/consts"
	"hotgo/internal/model"
)

func TestUserBroadcastMatchesApplicationAndUser(t *testing.T) {
	admin := &Client{User: &model.Identity{Id: 7, App: consts.AppAdmin}}
	api := &Client{User: &model.Identity{Id: 7, App: consts.AppApi}}
	message := &UserWResponse{App: consts.AppAdmin, UserID: 7}

	if !userBroadcastMatches(admin, message) {
		t.Fatal("admin session did not match its targeted application")
	}
	if userBroadcastMatches(api, message) {
		t.Fatal("same user ID in another application received the message")
	}
	if userBroadcastMatches(nil, message) || userBroadcastMatches(admin, nil) {
		t.Fatal("incomplete user broadcast unexpectedly matched")
	}
}
