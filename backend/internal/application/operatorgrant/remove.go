package operatorgrant

import (
	"context"
	"errors"
	"slices"
	"strconv"

	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/application/operatorcatalog"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	CommandRemoveItems = "player.remove_items"

	CodeRemoveLines    = "OPERATOR_REMOVE_LINES"
	CodeRemoveQuantity = "OPERATOR_REMOVE_QUANTITY"
	CodeRemoveKey      = "OPERATOR_REMOVE_KEY"
	CodeRemoveKind     = "OPERATOR_REMOVE_KIND"
	CodeRemoveHeld     = "OPERATOR_REMOVE_OVER_HELD"

	RemoveItemsMaxLines      = 50
	RemoveItemsMaxQuantity   = 1_000_000
	RemoveItemsPolicyVersion = "operator-remove-items-v1"
)

type removeItemLinePayload struct {
	ResourceKey string `json:"resource_key"`
	Quantity    int64  `json:"quantity"`
}

type removeItemsPayload struct {
	PlayerID int64                   `json:"player_id"`
	Lines    []removeItemLinePayload `json:"lines"`
	Logout   *bool                   `json:"logout,omitempty"`
}

type removeItemLine struct {
	index       int
	catalogueID string
	quantity    int64
	kind        grant.LineKind
	itemID      int64
	resourceKey string
}

func (line removeItemLine) rank() int {
	switch line.kind {
	case grant.ScalarCurrency:
		return 720
	case grant.Temporal:
		return 721
	default:
		return 722
	}
}

type RemoveItemsLineResult struct {
	ResourceKey string `json:"resource_key"`
	Kind        string `json:"kind"`
	Quantity    int64  `json:"quantity"`
	Balance     int64  `json:"balance"`
	ReceiptID   string `json:"receipt_id,omitempty"`
}

type RemoveItemsResult struct {
	PlayerID       int64                   `json:"player_id"`
	SemanticKey    string                  `json:"semantic_key"`
	Logout         bool                    `json:"logout"`
	SessionRevoked bool                    `json:"session_revoked"`
	Lines          []RemoveItemsLineResult `json:"lines"`
}

type RemoveSessionReader interface {
	FindLiveSessionIDsForPlayersTx(context.Context, tx.Queryer, []identity.PlayerID) ([]identity.SessionID, error)
}

// RemoveCommands applies player.remove_items on the operator bus: one
// transaction for every line, each through its I5 owner method.
type RemoveCommands struct {
	Catalogue operatorcatalog.Document
	Directory playerdirectory.OperatorReader
	Content   appi5.ContentRuntime
	Stacks    appi5.StackAdjusterTx
	Scalars   appi5.TxScalarDebiter
	Temporals appi5.TxTemporalDebiter
	Sessions  RemoveSessionReader
}

func (commands RemoveCommands) Handlers() map[string]operator.Handler {
	return map[string]operator.Handler{CommandRemoveItems: commands.removeHandler}
}

func (commands RemoveCommands) Module() operator.Module {
	return operator.Module{
		ID:         "player",
		Title:      "Players",
		Role:       operator.RoleRoot,
		LogChannel: "player",
		Commands: []operator.CommandSpec{
			{Name: CommandRemoveItems, Class: operator.ClassLive, Help: "Remove catalogue resources from one player in one transaction: bag stacks, scalar currencies and temporal resources.", Fields: []operator.Field{
				operator.NewField("player_id", operator.FieldInt, true, "player id").Bounded(1, 9_999_999_999),
				operator.NewField("lines", operator.FieldArray, true, "one to fifty {resource_key, quantity} lines; quantity 1 to 1000000"),
				operator.NewField("logout", operator.FieldBool, false, "log the player out after the commit so the client shows the new values").WithDefault(true),
			}},
		},
	}
}

func (commands RemoveCommands) removeHandler(ctx context.Context, scope tx.Scope, command operator.Command) (any, error) {
	var payload removeItemsPayload
	if err := decodePayload(command.Payload, &payload); err != nil {
		return nil, operator.Refuse(operator.CodePayloadInvalid, err.Error(), nil)
	}
	if payload.PlayerID <= 0 {
		return nil, operator.Refuse(operator.CodePayloadInvalid, "player_id must be a positive id", nil)
	}
	lines, err := validateRemoveLines(commands.Catalogue, payload.Lines)
	if err != nil {
		return nil, err
	}
	logout := payload.Logout == nil || *payload.Logout
	if commands.Directory == nil {
		return nil, operator.ErrUnavailable
	}
	if _, exists, readErr := commands.Directory.OperatorPlayerTx(ctx, scope.Tx, identity.PlayerID(payload.PlayerID)); readErr != nil {
		return nil, readErr
	} else if !exists {
		return nil, operator.Refuse(operator.CodePlayerUnknown, "the player does not exist", map[string]int64{"player_id": payload.PlayerID})
	}
	if commands.Content == nil {
		return nil, operator.ErrUnavailable
	}
	revision, bindErr := commands.Content.ActiveRevision(ctx, scope.Tx)
	if bindErr != nil {
		return nil, bindErr
	}
	operation, bindErr := appi5.BindContentRevision(scope.Operation, revision)
	if bindErr != nil {
		return nil, bindErr
	}
	scope.Operation = operation
	sessionRevoked := false
	if logout {
		if commands.Sessions == nil {
			return nil, operator.ErrUnavailable
		}
		live, sessionErr := commands.Sessions.FindLiveSessionIDsForPlayersTx(ctx, scope.Tx, []identity.PlayerID{identity.PlayerID(payload.PlayerID)})
		if sessionErr != nil {
			return nil, sessionErr
		}
		sessionRevoked = len(live) > 0
	}
	if _, err := scope.Tx.Exec(ctx, "SAVEPOINT operator_remove_items"); err != nil {
		return nil, err
	}
	results := make([]RemoveItemsLineResult, len(lines))
	for _, line := range lines {
		result, applyErr := commands.applyLine(ctx, scope, payload.PlayerID, command, line)
		if applyErr != nil {
			refusal := removeHeldRefusal(applyErr, line)
			if refusal == nil {
				return nil, applyErr
			}
			if _, rollbackErr := scope.Tx.Exec(ctx, "ROLLBACK TO SAVEPOINT operator_remove_items"); rollbackErr != nil {
				return nil, rollbackErr
			}
			if _, releaseErr := scope.Tx.Exec(ctx, "RELEASE SAVEPOINT operator_remove_items"); releaseErr != nil {
				return nil, releaseErr
			}
			return nil, refusal
		}
		results[line.index] = result
	}
	if _, err := scope.Tx.Exec(ctx, "RELEASE SAVEPOINT operator_remove_items"); err != nil {
		return nil, err
	}
	return RemoveItemsResult{PlayerID: payload.PlayerID, SemanticKey: command.Envelope.SemanticKey, Logout: logout, SessionRevoked: sessionRevoked, Lines: results}, nil
}

func (commands RemoveCommands) applyLine(ctx context.Context, scope tx.Scope, playerID int64, command operator.Command, line removeItemLine) (RemoveItemsLineResult, error) {
	player := identity.PlayerID(playerID)
	result := RemoveItemsLineResult{ResourceKey: line.catalogueID, Kind: string(line.kind), Quantity: line.quantity}
	switch line.kind {
	case grant.ScalarCurrency:
		if commands.Scalars == nil {
			return RemoveItemsLineResult{}, operator.ErrUnavailable
		}
		next, err := commands.Scalars.DebitScalarTx(ctx, scope.Tx, player, line.resourceKey, line.quantity, scope.Operation.StartedAt)
		if err != nil {
			return RemoveItemsLineResult{}, err
		}
		result.Balance = next.Amount
	case grant.Temporal:
		if commands.Temporals == nil {
			return RemoveItemsLineResult{}, operator.ErrUnavailable
		}
		next, err := commands.Temporals.DebitTemporalTx(ctx, scope.Tx, player, line.resourceKey, line.quantity, scope.Operation)
		if err != nil {
			return RemoveItemsLineResult{}, err
		}
		result.Balance = next.StoredAmount
	case grant.StackItem:
		if commands.Stacks == nil {
			return RemoveItemsLineResult{}, operator.ErrUnavailable
		}
		source := grant.SourceIdentity{Domain: "operator", Operation: "remove-items", BusinessKey: command.Envelope.SemanticKey, Occurrence: strconv.Itoa(line.index), PolicyVersion: RemoveItemsPolicyVersion}
		adjusted, err := commands.Stacks.AdjustStackTx(ctx, scope.Tx, identity.ActorContext{PlayerID: player}, source, line.itemID, -line.quantity, scope.Operation)
		if err != nil {
			return RemoveItemsLineResult{}, err
		}
		result.Balance = adjusted.AfterQuantity
		result.ReceiptID = adjusted.ReceiptID
	}
	return result, nil
}

func removeHeldRefusal(err error, line removeItemLine) *operator.Refusal {
	var balance *economy.InsufficientBalanceError
	if errors.As(err, &balance) {
		return operator.Refuse(CodeRemoveHeld, "the player holds less than the requested quantity", map[string]any{"resource_key": line.catalogueID, "held": balance.Held, "asked": line.quantity})
	}
	if errors.Is(err, economy.ErrInsufficientBalance) {
		return operator.Refuse(CodeRemoveHeld, "the player holds less than the requested quantity", map[string]any{"resource_key": line.catalogueID, "held": int64(0), "asked": line.quantity})
	}
	if line.kind != grant.StackItem && errors.Is(err, economy.ErrUnknownResource) {
		return operator.Refuse(CodeRemoveHeld, "the player holds no such resource", map[string]any{"resource_key": line.catalogueID, "held": int64(0), "asked": line.quantity})
	}
	return nil
}

func validateRemoveLines(catalogue operatorcatalog.Document, payload []removeItemLinePayload) ([]removeItemLine, error) {
	if len(payload) == 0 || len(payload) > RemoveItemsMaxLines {
		return nil, operator.Refuse(CodeRemoveLines, "lines must hold one to fifty entries", map[string]int{"limit": RemoveItemsMaxLines})
	}
	seen := make(map[string]struct{}, len(payload))
	out := make([]removeItemLine, 0, len(payload))
	for index, line := range payload {
		if line.ResourceKey == "" {
			return nil, operator.Refuse(CodeRemoveKey, "a line has no resource key", map[string]int{"line": index})
		}
		if line.Quantity < 1 || line.Quantity > RemoveItemsMaxQuantity {
			return nil, operator.Refuse(CodeRemoveQuantity, "a line quantity is outside the allowed range", map[string]any{"line": index, "min": 1, "max": RemoveItemsMaxQuantity})
		}
		if _, duplicate := seen[line.ResourceKey]; duplicate {
			return nil, operator.Refuse(CodeRemoveKey, "a resource key appears twice", map[string]any{"line": index, "resource_key": line.ResourceKey})
		}
		seen[line.ResourceKey] = struct{}{}
		grantLine, entry, found := catalogue.GrantLine(line.ResourceKey, line.Quantity)
		if !found {
			detail := map[string]any{"line": index, "resource_key": line.ResourceKey}
			if entry != nil {
				detail["reason"] = entry.Reason
			}
			return nil, operator.Refuse(CodeRemoveKey, "the resource key is unknown or the backend cannot remove it", detail)
		}
		if grantLine.Kind != grant.StackItem && grantLine.Kind != grant.ScalarCurrency && grantLine.Kind != grant.Temporal {
			return nil, operator.Refuse(CodeRemoveKind, "this resource kind cannot be removed", map[string]any{"line": index, "resource_key": line.ResourceKey, "kind": string(grantLine.Kind)})
		}
		out = append(out, removeItemLine{index: index, catalogueID: line.ResourceKey, quantity: line.Quantity, kind: grantLine.Kind, itemID: grantLine.ItemID, resourceKey: grantLine.ResourceKey})
	}
	slices.SortFunc(out, func(left, right removeItemLine) int {
		if left.rank() != right.rank() {
			return left.rank() - right.rank()
		}
		if left.catalogueID < right.catalogueID {
			return -1
		}
		if left.catalogueID > right.catalogueID {
			return 1
		}
		return 0
	})
	return out, nil
}
