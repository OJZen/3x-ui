package service

import (
	"errors"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func TestTsubasaRejectsDelayedStart(t *testing.T) {
	setupBulkDB(t)
	tsubasa := mkInbound(t, 15300, model.Tsubasa, `{"clients":[]}`)
	xray := mkInbound(t, 21001, model.VLESS, `{"clients":[]}`)
	svc := &ClientService{}
	client := model.Client{
		Email: "tsubasa-client", Enable: true, ID: "11111111-1111-1111-1111-111111111111",
		ExpiryTime: -time.Hour.Milliseconds(),
	}
	if err := svc.SyncInbound(nil, tsubasa.Id, []model.Client{client}); !errors.Is(err, errTsubasaDelayedStart) {
		t.Fatalf("attaching with delayed expiry returned %v", err)
	}
	client.ExpiryTime = time.Now().Add(time.Hour).UnixMilli()
	if err := svc.SyncInbound(nil, tsubasa.Id, []model.Client{client}); err != nil {
		t.Fatalf("attaching with a fixed expiry failed: %v", err)
	}
	want := client.ExpiryTime
	client.ExpiryTime = -time.Hour.Milliseconds()
	if err := svc.SyncInbound(nil, xray.Id, []model.Client{client}); !errors.Is(err, errTsubasaDelayedStart) {
		t.Fatalf("setting delayed expiry via a second inbound returned %v", err)
	}
	var saved model.ClientRecord
	if err := database.GetDB().Where("email = ?", client.Email).Take(&saved).Error; err != nil {
		t.Fatal(err)
	}
	if saved.ExpiryTime != want {
		t.Fatalf("failed edit changed client expiry to %d", saved.ExpiryTime)
	}
	if links, err := svc.ListForInbound(nil, xray.Id); err != nil || len(links) != 0 {
		t.Fatalf("failed edit left %d links on the second inbound, error = %v", len(links), err)
	}
}
