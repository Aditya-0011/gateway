package purge

import (
	"context"

	"gateway/grpc/clients"

	"github.com/Aditya-0011/infra-common/contracts/go/manager"
	"github.com/Aditya-0011/infra-common/contracts/go/tools"
	"github.com/Aditya-0011/infra-common/contracts/go/wallet"
)

type Service struct {
	Name  string
	Label string
	Purge func(ctx context.Context, adminID, targetID int32) error
	List  func(ctx context.Context, adminID int32) ([]int32, error)
}

func Services(cl *clients.Clients) []Service {
	return []Service{
		{
			Name:  "manager",
			Label: "Manager",
			Purge: func(ctx context.Context, adminID, targetID int32) error {
				_, err := cl.ManagerData.PurgeUser(ctx, &manager.PurgeUserRequest{UserId: adminID, TargetUserId: targetID})
				return err
			},
			List: func(ctx context.Context, adminID int32) ([]int32, error) {
				res, err := cl.ManagerData.ListUserIds(ctx, &manager.ListUserIdsRequest{UserId: adminID})
				return res.GetUserIds(), err
			},
		},
		{
			Name:  "wallet",
			Label: "Wallet",
			Purge: func(ctx context.Context, adminID, targetID int32) error {
				_, err := cl.WalletData.PurgeUser(ctx, &wallet.PurgeUserRequest{UserId: adminID, TargetUserId: targetID})
				return err
			},
			List: func(ctx context.Context, adminID int32) ([]int32, error) {
				res, err := cl.WalletData.ListUserIds(ctx, &wallet.ListUserIdsRequest{UserId: adminID})
				return res.GetUserIds(), err
			},
		},
		{
			Name:  "tools",
			Label: "Tools",
			Purge: func(ctx context.Context, adminID, targetID int32) error {
				_, err := cl.ToolsData.PurgeUser(ctx, &tools.PurgeUserRequest{UserId: adminID, TargetUserId: targetID})
				return err
			},
			List: func(ctx context.Context, adminID int32) ([]int32, error) {
				res, err := cl.ToolsData.ListUserIds(ctx, &tools.ListUserIdsRequest{UserId: adminID})
				return res.GetUserIds(), err
			},
		},
	}
}
