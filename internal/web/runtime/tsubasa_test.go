package runtime

import (
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func TestTsubasaRuntimeDoesNotRequireXray(t *testing.T) {
	local := &Local{}
	inbound := &model.Inbound{Id: 1, Protocol: model.Tsubasa, Enable: true}
	ctx := t.Context()
	if err := local.AddInbound(ctx, inbound); err != nil {
		t.Fatal(err)
	}
	if err := local.UpdateInbound(ctx, inbound, inbound); err != nil {
		t.Fatal(err)
	}
	if err := local.AddUser(ctx, inbound, map[string]any{"email": "tsubasa"}); err != nil {
		t.Fatal(err)
	}
	if err := local.RemoveUser(ctx, inbound, "tsubasa"); err != nil {
		t.Fatal(err)
	}
	if err := local.DelInbound(ctx, inbound); err != nil {
		t.Fatal(err)
	}
}
