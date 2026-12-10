package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/yourorg/music-api/config"
	"github.com/yourorg/music-api/internal/database"
	"github.com/yourorg/music-api/internal/module/gift"
)

func newGiftCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "gift", Short: "Manage gift settings"}
	cmd.AddCommand(&cobra.Command{
		Use:   "import-animations",
		Short: "Add the starter gift animations whose code does not exist yet (never overwrites rows)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			gdb, err := database.Open(cmd.Context(), cfg.Database.Main, "")
			if err != nil {
				return err
			}
			defer func() { _ = database.Close(gdb) }()
			svc := gift.NewService(gift.NewGormRepository(gdb), nil, nil).WithAnimations(gift.NewGormRepository(gdb))
			n, err := svc.ImportDefaultAnimations(cmd.Context())
			if err != nil {
				return fmt.Errorf("import gift animations (%d added before the error): %w", n, err)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "gift animations: %d added\n", n)
			return nil
		},
	})
	return cmd
}
