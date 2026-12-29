package cmd

import (
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/kern/dongxi/dongxi"
	"github.com/spf13/cobra"
)

var infoCmd = &cobra.Command{
	Use:   "info",
	Short: "Display Things Cloud account and sync state",
	Long:  `Display information about your Things Cloud account and history.`,
	RunE:  runInfo,
}

func runInfo(cmd *cobra.Command, args []string) error {
	if flagSkipSync {
		return printCachedInfo()
	}
	_, client, historyKey, err := loadState()
	if err != nil {
		return err
	}

	acct, err := client.GetAccount(client.Email())
	if err != nil {
		return fmt.Errorf("fetch account: %w", err)
	}

	histInfo, err := client.GetHistory(historyKey)
	if err != nil {
		return fmt.Errorf("fetch history info: %w", err)
	}

	statusLabel := strings.TrimPrefix(acct.Status, "SYAccountStatus")
	if flagJSON {
		return printJSON(InfoOutput{
			Email:         acct.Email,
			Status:        acct.Status,
			StatusLabel:   statusLabel,
			MaildropEmail: acct.MaildropEmail,
			HistoryKey:    historyKey,
			ServerIndex:   histInfo.LatestServerIndex,
			SchemaVersion: histInfo.LatestSchemaVersion,
			IsEmpty:       histInfo.IsEmpty,
			ContentSize:   histInfo.LatestTotalContentSize,
		})
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)

	fmt.Fprintln(w, "DONGXI INFO")
	fmt.Fprintln(w, "===========")
	fmt.Fprintf(w, "Account Email:\t%s\n", acct.Email)
	fmt.Fprintf(w, "Account Status:\t%s\n", statusLabel)
	fmt.Fprintf(w, "Maildrop Email:\t%s\n", acct.MaildropEmail)
	fmt.Fprintf(w, "History Key:\t%s\n", historyKey)
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "SYNC STATE")
	fmt.Fprintln(w, "----------")
	fmt.Fprintf(w, "Server Index:\t%d\n", histInfo.LatestServerIndex)
	fmt.Fprintf(w, "Schema Version:\t%d\n", histInfo.LatestSchemaVersion)
	fmt.Fprintf(w, "Is Empty:\t%v\n", histInfo.IsEmpty)
	fmt.Fprintf(w, "Total Content Size:\t%d bytes\n", histInfo.LatestTotalContentSize)
	fmt.Fprintf(w, "Report Generated:\t%s\n", time.Now().Format(time.RFC3339))

	return w.Flush()
}

// printCachedInfo reports only information available without a server call.
func printCachedInfo() error {
	cfg, err := dongxi.LoadConfig()
	if err != nil {
		return err
	}
	cache, err := dongxi.LoadCache()
	if err != nil {
		return err
	}
	lastSync := ""
	if cache.LastSyncUnix > 0 {
		lastSync = time.Unix(cache.LastSyncUnix, 0).UTC().Format(time.RFC3339)
	}
	if flagJSON {
		return printJSON(struct {
			Email       string `json:"email"`
			HistoryKey  string `json:"history_key"`
			CachedItems int    `json:"cached_items"`
			LastSync    string `json:"last_sync,omitempty"`
			CachedOnly  bool   `json:"cached_only"`
		}{Email: cfg.Email, HistoryKey: cache.HistoryKey, CachedItems: cache.ItemCount, LastSync: lastSync, CachedOnly: true})
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintf(w, "Account Email:\t%s\n", cfg.Email)
	fmt.Fprintf(w, "History Key:\t%s\n", cache.HistoryKey)
	fmt.Fprintf(w, "Cached records:\t%d\n", cache.ItemCount)
	if lastSync != "" {
		fmt.Fprintf(w, "Last sync:\t%s\n", lastSync)
	}
	fmt.Fprintln(w, "Using cached data.")
	return w.Flush()
}
