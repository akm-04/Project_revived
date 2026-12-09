package operatorgrant

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"gxb.local/backend/v2/internal/application/characterhero"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type heroTestDirectory struct {
	exists bool
	err    error
}

func (heroTestDirectory) FindPlayersTx(context.Context, tx.Queryer, playerdirectory.OperatorFind) ([]playerdirectory.OperatorPlayer, error) {
	return nil, errors.New("unused")
}

func (heroTestDirectory) OperatorPlayersTx(context.Context, tx.Queryer, []identity.PlayerID) ([]playerdirectory.OperatorPlayer, error) {
	return nil, nil
}

func (f heroTestDirectory) OperatorPlayerTx(_ context.Context, _ tx.Queryer, pid identity.PlayerID) (playerdirectory.OperatorPlayer, bool, error) {
	return playerdirectory.OperatorPlayer{PlayerID: pid}, f.exists, f.err
}

type heroTestEditor struct {
	result characterhero.OperatorHeroStatsResult
	err    error
	calls  int
	got    struct {
		admin   appi5.AdminOperator
		player  identity.PlayerID
		partner int64
		edit    characterhero.OperatorHeroStats
		key     string
	}
}

func (e *heroTestEditor) SetOperatorHeroStatsTx(_ context.Context, _ tx.Tx, admin appi5.AdminOperator, playerID identity.PlayerID, partnerID int64, edit characterhero.OperatorHeroStats, key string, _ operation.Context) (characterhero.OperatorHeroStatsResult, error) {
	e.calls++
	e.got.admin, e.got.player, e.got.partner, e.got.edit, e.got.key = admin, playerID, partnerID, edit, key
	return e.result, e.err
}

func TestHeroSetHandlerPassesOnePlayerAndTheEdit(t *testing.T) {
	editor := &heroTestEditor{result: characterhero.OperatorHeroStatsResult{PartnerID: 5, Level: 40, Star: 3, Color: 2, OldLevel: 1, OldStar: 1, OldColor: 1, StateVersion: 2}}
	commands := HeroCommands{Directory: heroTestDirectory{exists: true}, Editor: editor}
	payload := `{"target":{"player_ids":[42]},"hero":5,"level":40,"star":3,"color":2}`
	reply, err := commands.heroSetHandler(context.Background(), testScope(), heroTestCommand(t, payload))
	if err != nil {
		t.Fatal(err)
	}
	result, ok := reply.(characterhero.OperatorHeroStatsResult)
	if !ok || result.PartnerID != 5 || result.Level != 40 || result.OldLevel != 1 {
		t.Fatalf("reply = %+v", reply)
	}
	if editor.calls != 1 || editor.got.admin.ID != "root-op" || editor.got.admin.ReasonCode != "hero edit" || editor.got.player != identity.PlayerID(42) || editor.got.partner != 5 {
		t.Fatalf("editor received %+v", editor.got)
	}
	if editor.got.edit.Level == nil || *editor.got.edit.Level != 40 || editor.got.edit.Star == nil || *editor.got.edit.Star != 3 || editor.got.edit.Color == nil || *editor.got.edit.Color != 2 {
		t.Fatalf("edit = %+v", editor.got.edit)
	}
	if editor.got.key != "hero-key:42" {
		t.Fatalf("key = %q", editor.got.key)
	}
}

func TestHeroSetHandlerRefusesBeforeTheOwner(t *testing.T) {
	cases := map[string]struct {
		payload string
		code    string
	}{
		"two players":    {`{"target":{"player_ids":[1,2]},"hero":5,"level":2}`, CodeHeroTarget},
		"server target":  {`{"target":{"server_id":1},"hero":5,"level":2}`, CodeHeroTarget},
		"global target":  {`{"target":{"global":true},"hero":5,"level":2}`, CodeHeroTarget},
		"missing target": {`{"hero":5,"level":2}`, CodeHeroTarget},
		"zero hero":      {`{"target":{"player_ids":[42]},"hero":0,"level":2}`, operator.CodePayloadInvalid},
		"no fields":      {`{"target":{"player_ids":[42]},"hero":5}`, operator.CodePayloadInvalid},
		"level zero":     {`{"target":{"player_ids":[42]},"hero":5,"level":0}`, CodeHeroRange},
		"level too high": {`{"target":{"player_ids":[42]},"hero":5,"level":101}`, CodeHeroRange},
		"star zero":      {`{"target":{"player_ids":[42]},"hero":5,"star":0}`, CodeHeroRange},
		"star too high":  {`{"target":{"player_ids":[42]},"hero":5,"star":9}`, CodeHeroRange},
		"color zero":     {`{"target":{"player_ids":[42]},"hero":5,"color":0}`, CodeHeroRange},
		"color too high": {`{"target":{"player_ids":[42]},"hero":5,"color":17}`, CodeHeroRange},
		"unknown field":  {`{"target":{"player_ids":[42]},"hero":5,"level":2,"exp":0}`, operator.CodePayloadInvalid},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			editor := &heroTestEditor{}
			commands := HeroCommands{Directory: heroTestDirectory{exists: true}, Editor: editor}
			_, err := commands.heroSetHandler(context.Background(), testScope(), heroTestCommand(t, testCase.payload))
			var refusal *operator.Refusal
			if !errors.As(err, &refusal) || refusal.Code != testCase.code {
				t.Fatalf("error = %v, want %s", err, testCase.code)
			}
			if editor.calls != 0 {
				t.Fatal("a refused payload reached the owner")
			}
		})
	}
}

func TestHeroSetHandlerRefusesUnknownPlayerBeforeTheOwner(t *testing.T) {
	editor := &heroTestEditor{}
	commands := HeroCommands{Directory: heroTestDirectory{}, Editor: editor}
	_, err := commands.heroSetHandler(context.Background(), testScope(), heroTestCommand(t, `{"target":{"player_ids":[42]},"hero":5,"level":2}`))
	var refusal *operator.Refusal
	if !errors.As(err, &refusal) || refusal.Code != operator.CodePlayerUnknown {
		t.Fatalf("error = %v", err)
	}
	if editor.calls != 0 {
		t.Fatal("an unknown player reached the owner")
	}
}

func TestHeroSetHandlerMapsOwnerRefusals(t *testing.T) {
	identityConflict := receipt.ConflictError{Identity: receipt.Identity{OwnerKind: "player", OwnerKey: "42", Domain: "character-hero", Operation: "operator-hero-set-stats", SemanticKey: "root-op:hero-key:42"}}
	cases := map[string]struct {
		err  error
		code string
	}{
		"unknown hero": {characterhero.ErrHeroNotFound, CodeHeroUnknown},
		"dynamic cap":  {&characterhero.OperatorHeroRangeError{Field: "level", Requested: 90, Min: 1, Max: 80}, CodeHeroRange},
		"key reused":   {&identityConflict, operator.CodeKeyReused},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			editor := &heroTestEditor{err: testCase.err}
			commands := HeroCommands{Directory: heroTestDirectory{exists: true}, Editor: editor}
			_, err := commands.heroSetHandler(context.Background(), testScope(), heroTestCommand(t, `{"target":{"player_ids":[42]},"hero":5,"level":2}`))
			var refusal *operator.Refusal
			if !errors.As(err, &refusal) || refusal.Code != testCase.code {
				t.Fatalf("error = %v, want %s", err, testCase.code)
			}
		})
	}
}

func TestHeroCommandsMergeIntoThePlayerModuleWithTheRead(t *testing.T) {
	module := operator.MergeModules([]operator.Module{operator.PlayerModule()}, []operator.Module{HeroCommands{}.Module()})[0]
	bound, err := module.BindCommands(HeroCommands{}.Handlers())
	if err != nil {
		t.Fatal(err)
	}
	foundCommand := false
	for _, command := range bound.Commands {
		if command.Name == CommandHeroSet {
			foundCommand = command.Handler != nil
		}
	}
	if !foundCommand {
		t.Fatal("player.hero.set is not declared with its handler")
	}
	foundRead := false
	for _, read := range module.Reads {
		if read.Name == "player.heroes" {
			foundRead = true
		}
	}
	if !foundRead {
		t.Fatal("player.heroes is not declared")
	}
}

func heroTestCommand(t *testing.T, payload string) operator.Command {
	t.Helper()
	command, err := operator.NewCommand(CommandHeroSet, operator.Envelope{Principal: "root-op", Role: operator.RoleRoot, Scope: "global", Reason: "hero edit", SemanticKey: "hero-key"}, json.RawMessage(payload))
	if err != nil {
		t.Fatal(err)
	}
	return command
}
