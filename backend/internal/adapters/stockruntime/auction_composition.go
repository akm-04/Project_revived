package stockruntime

import (
	"gxb.local/backend/v2/internal/adapters/postgres/auctionstore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	app "gxb.local/backend/v2/internal/application/auction"
	gen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	rt "gxb.local/backend/v2/internal/application/realtimeauth"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// AuctionDependencies are the owners the production server and the native test
// pass to the one I10B composition constructor.
type AuctionDependencies struct {
	Timed       gen.TimedRunner
	Fresh       tx.Queryer
	Content     contentstore.Store
	Values      i5store.Store
	Receipts    kernelstore.Store
	ReceiptRead kernelstore.Reader
	Authority   rt.GameplayAuthorityPort
}

// AuctionComposition is the composed I10B owner plus its dispatcher.
type AuctionComposition struct {
	Service    app.Service
	Dispatcher AuctionDispatcher
}

func NewAuctionComposition(deps AuctionDependencies) AuctionComposition {
	service := app.Service{
		Timed:       deps.Timed,
		Fresh:       deps.Fresh,
		Content:     deps.Content,
		Store:       auctionstore.Store{},
		Fence:       deps.Values,
		Directory:   i4store.PlayerDirectoryReader{},
		Servers:     i4store.ServerNames{},
		Debiter:     appi5.MaterialCostDebiter{Store: deps.Values, Content: deps.Content},
		Mail:        appi5.SettlementMail{Store: deps.Values},
		Receipts:    deps.Receipts,
		ReceiptRead: deps.ReceiptRead,
	}
	return AuctionComposition{Service: service, Dispatcher: AuctionDispatcher{Authority: deps.Authority, Service: service}}
}
