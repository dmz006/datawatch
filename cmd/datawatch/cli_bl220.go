// BL220 — CLI surface parity for analytics and proxy config (G13/G14).

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dmz006/datawatch/internal/config"
	"github.com/dmz006/datawatch/internal/mcp"
	"github.com/dmz006/datawatch/internal/settings"
)

// ----- BL220-G14 analytics ---------------------------------------------------

func newAnalyticsCmd() *cobra.Command {
	var rangeStr string
	cmd := &cobra.Command{
		Use:   "analytics",
		Short: "Historical session analytics",
		RunE: func(*cobra.Command, []string) error {
			path := "/api/analytics"
			if rangeStr != "" {
				path += "?range=" + rangeStr
			}
			return daemonGet(path)
		},
	}
	cmd.Flags().StringVar(&rangeStr, "range", "", "Time range: 7d, 14d, 30d, 90d (default: 30d)")
	return cmd
}

// ----- BL220-G13 proxy config ------------------------------------------------

// daemonGetSection calls GET <path>, parses the JSON response, and prints
// only the named top-level section.  Falls back to the full response if
// JSON parsing fails.
func daemonGetSection(path, section string) error {
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Get(daemonURL() + path)
	if err != nil {
		return fmt.Errorf("daemon not reachable (%s): %w", daemonURL(), err)
	}
	defer resp.Body.Close() //nolint:errcheck
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(body))
	}
	var full map[string]json.RawMessage
	if err := json.Unmarshal(body, &full); err != nil {
		prettyPrint(body)
		return nil
	}
	if sec, ok := full[section]; ok {
		prettyPrint(sec)
		return nil
	}
	fmt.Println("{}")
	return nil
}

func init() { config.SetProxyTemplate(proxyTemplateLines) }

func proxyTemplateLines(cfg *config.Config) []config.TemplateLine {
	// The generated file words these three differently from the table.
	wording := map[string]string{
		"proxy.enabled":                   "Enable proxy aggregation mode",
		"proxy.circuit_breaker_threshold": "Failures before marking server down",
		"proxy.circuit_breaker_reset":     "Seconds before retrying downed server",
	}
	var lines []config.TemplateLine
	for _, s := range mcp.ProxySettings() {
		comment := wording[s.Key]
		if comment == "" {
			comment = s.Description
		}
		if s.Type.Kind != settings.Bool {
			comment = fmt.Sprintf("%s (default %v)", comment, s.Default)
		}
		lines = append(lines, config.TemplateLine{
			Key:     strings.TrimPrefix(s.Key, "proxy."),
			Value:   reflect.ValueOf(s.Field(cfg)).Elem().Interface(),
			Comment: comment,
		})
	}
	return lines
}

func newProxyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "proxy",
		Short: "Reverse-proxy aggregation config",
	}
	cmd.AddCommand(newProxyConfigGetCmd(), newProxyConfigSetCmd())
	return cmd
}

func newProxyConfigGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "config-get",
		Short: "Show proxy aggregation config",
		RunE:  func(*cobra.Command, []string) error { return daemonGetSection("/api/config", "proxy") },
	}
}

func newProxyConfigSetCmd() *cobra.Command {
	flags := map[string]string{}
	bools := map[string]*bool{}
	numbers := map[string]*int{}
	cmd := &cobra.Command{
		Use:   "config-set",
		Short: "Update proxy aggregation config",
		RunE: func(cmd *cobra.Command, _ []string) error {
			patch := map[string]any{}
			for key, flag := range flags {
				if !cmd.Flags().Changed(flag) {
					continue
				}
				if v, ok := bools[key]; ok {
					patch[key] = *v
				} else {
					patch[key] = *numbers[key]
				}
			}
			if len(patch) == 0 {
				fmt.Println("no fields provided — nothing updated")
				return nil
			}
			return daemonJSON(http.MethodPut, "/api/config", patch)
		},
	}
	for _, s := range mcp.ProxySettings() {
		flag := strings.ReplaceAll(strings.TrimPrefix(s.Key, "proxy."), "_", "-")
		flags[s.Key] = flag
		if s.Type.Kind == settings.Bool {
			bools[s.Key] = cmd.Flags().Bool(flag, false, "Enable or disable proxy aggregation")
		} else {
			numbers[s.Key] = cmd.Flags().Int(flag, 0, mcp.ProxySettingHelp(s))
		}
	}
	return cmd
}
