package cmd

// arcanflows studio — Studio flows from the terminal (PROPOSAL-148 S5, R13):
// node types and quota, flows, estimate and dry run, an idempotent run that
// can be watched node by node, run history, assets and uploads. Works with a
// session or a workspace API key (scopes studio.read, studio.run).

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/arcanflows/cli/internal/api"
	"github.com/arcanflows/cli/internal/render"
	"github.com/spf13/cobra"
)

var studioCmd = &cobra.Command{
	Use:   "studio",
	Short: "Render Studio flows: node types, quota, flows, runs, assets",
	Long: `Studio turns a graph of media nodes (image, video, voice, music, assemble…)
into a rendered result. From a session or a workspace API key (scopes
studio.read, studio.run).

Examples:
  arcanflows studio node-types
  arcanflows studio flows create --file teaser.json
  arcanflows studio run <flow> --dry-run
  arcanflows studio run <flow> --watch --download ./out
  arcanflows studio runs <flow>
  arcanflows studio assets download <asset> --output teaser.mp4`,
}

var studioNodeTypesCmd = &cobra.Command{Use: "node-types", Short: "The node types a flow may hold, with their config keys", RunE: runStudioNodeTypes}
var studioQuotaCmd = &cobra.Command{Use: "quota", Short: "What the workspace may still render this period", RunE: runStudioQuota}
var studioFlowsCmd = &cobra.Command{Use: "flows", Short: "List, show, create and delete flows"}
var studioFlowsListCmd = &cobra.Command{Use: "list", Short: "List the workspace's flows", RunE: runStudioFlowsList}
var studioFlowsGetCmd = &cobra.Command{Use: "get <flow>", Short: "Show a flow: nodes, their results, the live run", Args: cobra.ExactArgs(1), RunE: runStudioFlowsGet}
var studioFlowsCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a flow from a JSON file ({name, description, graph{nodes, edges}})",
	RunE:  runStudioFlowsCreate,
}
var studioFlowsDeleteCmd = &cobra.Command{Use: "delete <flow>", Short: "Delete a flow (its media stays in the library)", Args: cobra.ExactArgs(1), RunE: runStudioFlowsDelete}
var studioEstimateCmd = &cobra.Command{Use: "estimate <flow>", Short: "Price a run before spending anything", Args: cobra.ExactArgs(1), RunE: runStudioEstimate}
var studioRunCmd = &cobra.Command{
	Use:   "run <flow>",
	Short: "Render a flow (or part of it) exactly once; --watch follows node by node",
	Long: `Starts a render. An Idempotency-Key is always sent (yours with --idempotency-key,
else a fresh one that is printed): the same key within a day returns the run
already started, so a retry never renders twice. --dry-run only checks.

Examples:
  arcanflows studio run 7c2e --dry-run
  arcanflows studio run 7c2e --watch
  arcanflows studio run 7c2e --mode from_node --nodes n3 --idempotency-key teaser-v2`,
	Args: cobra.ExactArgs(1),
	RunE: runStudioRun,
}
var studioRunsCmd = &cobra.Command{Use: "runs <flow>", Short: "Run history with every node's result", Args: cobra.ExactArgs(1), RunE: runStudioRuns}
var studioCancelCmd = &cobra.Command{Use: "cancel <flow>", Short: "Stop the flow's live run", Args: cobra.ExactArgs(1), RunE: runStudioCancel}
var studioAssetsCmd = &cobra.Command{Use: "assets", Short: "The media library: list, show, download"}
var studioAssetsListCmd = &cobra.Command{Use: "list", Short: "List assets", RunE: runStudioAssetsList}
var studioAssetsGetCmd = &cobra.Command{Use: "get <asset>", Short: "Show an asset", Args: cobra.ExactArgs(1), RunE: runStudioAssetsGet}
var studioAssetsDownloadCmd = &cobra.Command{Use: "download <asset>", Short: "Download an asset's file", Args: cobra.ExactArgs(1), RunE: runStudioAssetsDownload}
var studioUploadCmd = &cobra.Command{Use: "upload <file>", Short: "Upload an image, clip or audio file to the library (≤ 200 MB)", Args: cobra.ExactArgs(1), RunE: runStudioUpload}

func init() {
	studioFlowsCreateCmd.Flags().String("file", "", "JSON file with the flow (required)")
	studioFlowsCreateCmd.Flags().String("name", "", "flow name (overrides the file's)")
	_ = studioFlowsCreateCmd.MarkFlagRequired("file")
	for _, c := range []*cobra.Command{studioRunCmd, studioEstimateCmd} {
		c.Flags().String("mode", "all", "all | node | from_node")
		c.Flags().StringSlice("nodes", nil, "node ids for --mode node or from_node")
	}
	studioRunCmd.Flags().Bool("dry-run", false, "check whether the run would start, and why not; renders nothing")
	studioRunCmd.Flags().String("idempotency-key", "", "your own key (1–120 chars); the same key within a day returns the same run")
	studioRunCmd.Flags().Bool("watch", false, "follow the run node by node and print the result URLs")
	studioRunCmd.Flags().String("download", "", "with --watch: save the final results to this directory")
	studioRunCmd.Flags().Duration("interval", 5*time.Second, "polling interval for --watch")
	studioRunCmd.Flags().Duration("timeout", time.Hour, "give up watching after this long (the run continues)")
	studioRunsCmd.Flags().Int("last", 10, "how many runs")
	studioAssetsListCmd.Flags().String("kind", "", "image | video | audio | text")
	studioAssetsListCmd.Flags().Int("limit", 50, "how many")
	studioAssetsListCmd.Flags().Int("offset", 0, "skip this many")
	studioAssetsDownloadCmd.Flags().String("output", "", "file path or directory (default: the server's file name, in the current directory)")

	studioFlowsCmd.AddCommand(studioFlowsListCmd, studioFlowsGetCmd, studioFlowsCreateCmd, studioFlowsDeleteCmd)
	studioAssetsCmd.AddCommand(studioAssetsListCmd, studioAssetsGetCmd, studioAssetsDownloadCmd)
	studioCmd.AddCommand(studioNodeTypesCmd, studioQuotaCmd, studioFlowsCmd, studioEstimateCmd, studioRunCmd, studioRunsCmd, studioCancelCmd, studioAssetsCmd, studioUploadCmd)
	rootCmd.AddCommand(studioCmd)
}

// ---- shapes

type studioFlow struct {
	ID           string                 `json:"id"`
	Name         string                 `json:"name"`
	Description  string                 `json:"description,omitempty"`
	Status       string                 `json:"status"`
	Graph        map[string]interface{} `json:"graph,omitempty"`
	RunStatus    string                 `json:"run_status,omitempty"`
	RunCompleted int                    `json:"run_completed,omitempty"`
	RunTotal     int                    `json:"run_total,omitempty"`
	Rev          string                 `json:"rev,omitempty"`
	UpdatedAt    string                 `json:"updated_at,omitempty"`
}

type studioRun struct {
	ID             string   `json:"id"`
	FlowID         string   `json:"flow_id"`
	Status         string   `json:"status"`
	Plan           []string `json:"plan"`
	Remaining      []string `json:"remaining"`
	FailedNodes    []string `json:"failed_nodes"`
	Running        []string `json:"running"`
	CompletedCount int      `json:"completed_count"`
	CostUSD        float64  `json:"cost_usd"`
	CreatedAt      string   `json:"created_at"`
	FinishedAt     string   `json:"finished_at,omitempty"`
	Nodes          []struct {
		NodeID    string `json:"node_id"`
		NodeType  string `json:"node_type"`
		Status    string `json:"status"`
		Error     string `json:"error,omitempty"`
		LatencyMs int64  `json:"latency_ms"`
	} `json:"nodes,omitempty"`
}

type studioNodeState struct {
	NodeID    string `json:"node_id"`
	AssetID   string `json:"asset_id,omitempty"`
	IsActive  bool   `json:"is_active"`
	Stale     bool   `json:"stale"`
	LastError string `json:"last_error,omitempty"`
}

type studioFlowState struct {
	Flow      studioFlow        `json:"flow"`
	NodeState []studioNodeState `json:"node_state"`
	Run       *studioRun        `json:"run,omitempty"`
	Rev       string            `json:"rev"`
}

type studioAsset struct {
	ID        string  `json:"id"`
	Kind      string  `json:"kind"`
	URL       string  `json:"url,omitempty"`
	DurationS float64 `json:"duration_s,omitempty"`
	Width     int     `json:"width,omitempty"`
	Height    int     `json:"height,omitempty"`
	SizeBytes int64   `json:"size_bytes,omitempty"`
	Format    string  `json:"format,omitempty"`
	Source    string  `json:"source"`
	CreatedAt string  `json:"created_at"`
	Text      string  `json:"text_content,omitempty"`
}

type planProblem struct {
	NodeID   string `json:"node_id"`
	NodeType string `json:"node_type"`
	Label    string `json:"label"`
	Message  string `json:"message"`
}

// graphNode is the part of a flow's node the CLI reads.
type graphNode struct {
	ID    string
	Type  string
	Label string
}

// graphNodes and graphEdges read the stored graph loosely: the server keeps it as sent.
func graphNodes(graph map[string]interface{}) []graphNode {
	var out []graphNode
	nodes, _ := graph["nodes"].([]interface{})
	for _, n := range nodes {
		m, _ := n.(map[string]interface{})
		id, _ := m["id"].(string)
		data, _ := m["data"].(map[string]interface{})
		typ, _ := data["node_type"].(string)
		label, _ := data["label"].(string)
		out = append(out, graphNode{ID: id, Type: typ, Label: label})
	}
	return out
}

func graphEdges(graph map[string]interface{}) [][2]string {
	var out [][2]string
	edges, _ := graph["edges"].([]interface{})
	for _, e := range edges {
		m, _ := e.(map[string]interface{})
		s, _ := m["source"].(string)
		t, _ := m["target"].(string)
		out = append(out, [2]string{s, t})
	}
	return out
}

// terminalNodes returns the plan's nodes that feed no other node of the plan:
// the run's results, as the studio.run.completed event reports them.
func terminalNodes(plan []string, edges [][2]string) []string {
	in := map[string]bool{}
	for _, id := range plan {
		in[id] = true
	}
	feeds := map[string]bool{}
	for _, e := range edges {
		if in[e[0]] && in[e[1]] {
			feeds[e[0]] = true
		}
	}
	var out []string
	for _, id := range plan {
		if !feeds[id] {
			out = append(out, id)
		}
	}
	return out
}

func getFlowState(client *api.Client, flowID string) (*studioFlowState, error) {
	var st studioFlowState
	if err := client.Get("/api/v1/studio/flows/"+flowID, &st); err != nil {
		return nil, friendly(err)
	}
	return &st, nil
}

func resolveFlow(client *api.Client, arg string) (string, error) {
	if isUUID(arg) {
		return arg, nil
	}
	var out struct {
		Flows []studioFlow `json:"flows"`
	}
	if err := client.Get("/api/v1/studio/flows", &out); err != nil {
		return "", friendly(err)
	}
	a := strings.ToLower(arg)
	var exact, prefix []studioFlow
	for _, f := range out.Flows {
		switch {
		case strings.EqualFold(f.Name, arg):
			exact = append(exact, f)
		case strings.HasPrefix(strings.ToLower(f.ID), a) || strings.HasPrefix(strings.ToLower(f.Name), a):
			prefix = append(prefix, f)
		}
	}
	for _, set := range [][]studioFlow{exact, prefix} {
		if len(set) == 1 {
			return set[0].ID, nil
		}
		if len(set) > 1 {
			return "", fmt.Errorf("%q matches %d flows — give the id", arg, len(set))
		}
	}
	return "", fmt.Errorf("no flow named or identified by %q — see 'arcanflows studio flows list'", arg)
}

// ---- node types, quota

func runStudioNodeTypes(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	var types []struct {
		Type        string   `json:"type"`
		Label       string   `json:"label"`
		Produces    string   `json:"produces,omitempty"`
		Engine      string   `json:"engine,omitempty"`
		QuotaBucket string   `json:"quota_bucket,omitempty"`
		Executes    bool     `json:"executes"`
		ConfigKeys  []string `json:"config_keys"`
	}
	if err := client.Get("/api/v1/studio/node-types", &types); err != nil {
		return friendly(err)
	}
	if wantJSON() {
		return printJSON(types)
	}
	var rows [][]string
	for _, t := range types {
		rows = append(rows, []string{t.Type, t.Label, t.Produces, t.Engine, t.QuotaBucket, strings.Join(t.ConfigKeys, ", ")})
	}
	render.Table([]string{"Type", "Label", "Produces", "Engine", "Quota", "Config keys"}, rows)
	return nil
}

func runStudioQuota(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	var buckets []struct {
		Key       string   `json:"key"`
		Label     string   `json:"label"`
		Unit      string   `json:"unit"`
		Used      int64    `json:"used"`
		Limit     *int64   `json:"limit"`
		Remaining *int64   `json:"remaining"`
		Allowed   bool     `json:"allowed"`
		Exceeded  bool     `json:"exceeded"`
		NodeTypes []string `json:"node_types"`
	}
	if err := client.Get("/api/v1/studio/quota", &buckets); err != nil {
		return friendly(err)
	}
	if wantJSON() {
		return printJSON(buckets)
	}
	var rows [][]string
	for _, b := range buckets {
		limit, remaining := "unlimited", ""
		if b.Limit != nil {
			limit = fmt.Sprintf("%d", *b.Limit)
		}
		if b.Remaining != nil {
			remaining = fmt.Sprintf("%d", *b.Remaining)
		}
		state := render.Green + "ok" + render.Reset
		switch {
		case !b.Allowed:
			state = render.Red + "not in plan" + render.Reset
		case b.Exceeded:
			state = render.Red + "exceeded" + render.Reset
		}
		rows = append(rows, []string{b.Label, b.Unit, fmt.Sprintf("%d", b.Used), limit, remaining, state})
	}
	render.Table([]string{"Bucket", "Unit", "Used", "Limit", "Remaining", "State"}, rows)
	return nil
}

// ---- flows

func runStudioFlowsList(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	var out struct {
		Flows []studioFlow `json:"flows"`
		Count int          `json:"count"`
	}
	if err := client.Get("/api/v1/studio/flows", &out); err != nil {
		return friendly(err)
	}
	if wantJSON() {
		return printJSON(out.Flows)
	}
	if len(out.Flows) == 0 {
		render.Info("No flows yet. Create one: arcanflows studio flows create --file flow.json")
		return nil
	}
	var rows [][]string
	for _, f := range out.Flows {
		run := ""
		if f.RunStatus != "" {
			run = fmt.Sprintf("%s %d/%d", colorStatus(f.RunStatus), f.RunCompleted, f.RunTotal)
		}
		rows = append(rows, []string{short(f.ID), f.Name, colorStatus(f.Status), run, clock(f.UpdatedAt)})
	}
	render.Table([]string{"ID", "Name", "Status", "Run", "Updated"}, rows)
	fmt.Fprintf(os.Stderr, "\n%s%d flows%s\n", render.Dim, len(out.Flows), render.Reset)
	return nil
}

func runStudioFlowsGet(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	flowID, err := resolveFlow(client, args[0])
	if err != nil {
		return err
	}
	st, err := getFlowState(client, flowID)
	if err != nil {
		return err
	}
	if wantJSON() {
		return printJSON(st)
	}
	f := st.Flow
	fmt.Printf("\n  %sFlow:%s    %s\n", render.Dim, render.Reset, f.Name)
	fmt.Printf("  %sID:%s      %s\n", render.Dim, render.Reset, f.ID)
	rev := st.Rev
	if rev == "" {
		rev = f.Rev
	}
	fmt.Printf("  %sStatus:%s  %s   %srev%s %s\n", render.Dim, render.Reset, colorStatus(f.Status), render.Dim, render.Reset, rev)
	if st.Run != nil {
		fmt.Printf("  %sRun:%s     %s %d/%d, %s\n", render.Dim, render.Reset, colorStatus(st.Run.Status), st.Run.CompletedCount, len(st.Run.Plan), usd(st.Run.CostUSD))
	}
	fmt.Println()
	assets := map[string]studioNodeState{}
	for _, ns := range st.NodeState {
		if ns.IsActive {
			assets[ns.NodeID] = ns
		}
	}
	var rows [][]string
	for _, n := range graphNodes(f.Graph) {
		result := render.Dim + "—" + render.Reset
		if ns, ok := assets[n.ID]; ok && ns.AssetID != "" {
			result = short(ns.AssetID)
			if ns.Stale {
				result += render.Yellow + " stale" + render.Reset
			}
		} else if ok && ns.LastError != "" {
			result = render.Red + truncate(ns.LastError, 40) + render.Reset
		}
		rows = append(rows, []string{n.ID, n.Type, n.Label, result})
	}
	render.Table([]string{"Node", "Type", "Label", "Result asset"}, rows)
	fmt.Println()
	return nil
}

func runStudioFlowsCreate(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	file, _ := cmd.Flags().GetString("file")
	name, _ := cmd.Flags().GetString("name")
	data, err := os.ReadFile(file)
	if err != nil {
		return fmt.Errorf("reading %s: %w", file, err)
	}
	var body map[string]interface{}
	if err := json.Unmarshal(data, &body); err != nil {
		return fmt.Errorf("%s is not JSON: %w", file, err)
	}
	if _, ok := body["graph"]; !ok {
		if _, hasNodes := body["nodes"]; hasNodes { // a bare graph: wrap it
			body = map[string]interface{}{"graph": body}
		} else {
			return errors.New("the file needs a \"graph\" with \"nodes\" and \"edges\" (see arcanflows studio node-types)")
		}
	}
	if name != "" {
		body["name"] = name
	}
	if _, ok := body["name"]; !ok {
		body["name"] = strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
	}
	var f studioFlow
	if err := client.Post("/api/v1/studio/flows", body, &f); err != nil {
		return friendly(err)
	}
	if wantJSON() {
		return printJSON(f)
	}
	render.Success(fmt.Sprintf("Flow %q created: %s (%d nodes)", f.Name, f.ID, len(graphNodes(f.Graph))))
	fmt.Fprintf(os.Stderr, "  Check it: arcanflows studio run %s --dry-run   Render it: arcanflows studio run %s --watch\n", short(f.ID), short(f.ID))
	return nil
}

func runStudioFlowsDelete(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	flowID, err := resolveFlow(client, args[0])
	if err != nil {
		return err
	}
	if !render.Confirm(fmt.Sprintf("Delete flow %s? Its media stays in the library.", short(flowID))) {
		return nil
	}
	if err := client.Delete("/api/v1/studio/flows/" + flowID); err != nil {
		return friendly(err)
	}
	render.Success("Flow deleted")
	return nil
}

// ---- estimate, run, watch

func runRequest(cmd *cobra.Command) map[string]interface{} {
	mode, _ := cmd.Flags().GetString("mode")
	nodes, _ := cmd.Flags().GetStringSlice("nodes")
	body := map[string]interface{}{"mode": mode}
	if len(nodes) > 0 {
		body["node_ids"] = nodes
	}
	return body
}

func runStudioEstimate(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	flowID, err := resolveFlow(client, args[0])
	if err != nil {
		return err
	}
	var out struct {
		Nodes []struct {
			NodeID string   `json:"node_id"`
			Type   string   `json:"type"`
			Cost   *float64 `json:"cost_usd"`
			Engine string   `json:"engine,omitempty"`
			Why    string   `json:"why,omitempty"`
		} `json:"nodes"`
		TotalUSD float64 `json:"total_usd"`
		Complete bool    `json:"complete"`
	}
	if err := client.Post("/api/v1/studio/flows/"+flowID+"/estimate", runRequest(cmd), &out); err != nil {
		return friendly(err)
	}
	if wantJSON() {
		return printJSON(out)
	}
	var rows [][]string
	for _, n := range out.Nodes {
		cost := render.Dim + "unknown" + render.Reset
		if n.Cost != nil {
			cost = usd(*n.Cost)
		}
		rows = append(rows, []string{n.NodeID, n.Type, n.Engine, cost, n.Why})
	}
	render.Table([]string{"Node", "Type", "Engine", "Cost", "Note"}, rows)
	total := usd(out.TotalUSD)
	if !out.Complete {
		total += render.Dim + " (some nodes have no known price)" + render.Reset
	}
	fmt.Printf("\n  %sEstimated total:%s %s\n\n", render.Bold, render.Reset, total)
	return nil
}

func printProblems(label string, problems []planProblem) {
	if len(problems) == 0 {
		return
	}
	fmt.Printf("\n  %s%s%s\n", render.Bold, label, render.Reset)
	var rows [][]string
	for _, p := range problems {
		rows = append(rows, []string{p.NodeID, p.NodeType, p.Label, p.Message})
	}
	render.Table([]string{"Node", "Type", "Label", "Why"}, rows)
}

func newIdempotencyKey() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "cli-" + hex.EncodeToString(b)
}

func runStudioRun(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	flowID, err := resolveFlow(client, args[0])
	if err != nil {
		return err
	}
	dryRun, _ := cmd.Flags().GetBool("dry-run")
	key, _ := cmd.Flags().GetString("idempotency-key")
	watch, _ := cmd.Flags().GetBool("watch")
	download, _ := cmd.Flags().GetString("download")
	interval, _ := cmd.Flags().GetDuration("interval")
	timeout, _ := cmd.Flags().GetDuration("timeout")
	body := runRequest(cmd)

	if dryRun {
		body["dry_run"] = true
		var chk struct {
			OK       bool          `json:"ok"`
			Plan     []string      `json:"plan"`
			Problems []planProblem `json:"problems"`
			Skipped  []planProblem `json:"skipped"`
			RunID    string        `json:"run_id,omitempty"`
		}
		if _, err := client.PostH("/api/v1/studio/flows/"+flowID+"/run", nil, body, &chk); err != nil {
			return friendly(err)
		}
		if wantJSON() {
			return printJSON(chk)
		}
		if chk.OK {
			render.Success(fmt.Sprintf("The run would start: %d node(s) in order %s", len(chk.Plan), strings.Join(chk.Plan, " → ")))
		} else {
			render.Warning("The run would be refused")
		}
		printProblems("Problems", chk.Problems)
		printProblems("Skipped (already rendered, or outside the selection)", chk.Skipped)
		if chk.RunID != "" {
			fmt.Printf("\n  %sA run is live:%s %s\n", render.Yellow, render.Reset, chk.RunID)
		}
		fmt.Println()
		if !chk.OK {
			return errors.New("the check refused the run")
		}
		return nil
	}

	if key == "" {
		key = newIdempotencyKey()
	}
	var acc struct {
		Status   string        `json:"status"`
		Plan     []string      `json:"plan"`
		Skipped  []planProblem `json:"skipped"`
		RunID    string        `json:"run_id,omitempty"`
		Replayed bool          `json:"replayed,omitempty"`
	}
	var status int
	// One transport retry under the SAME key: that is what the key is for.
	for attempt := 0; attempt < 2; attempt++ {
		status, err = client.PostH("/api/v1/studio/flows/"+flowID+"/run", map[string]string{"Idempotency-Key": key}, body, &acc)
		var ae *api.APIError
		if err == nil || errors.As(err, &ae) {
			break
		}
		time.Sleep(time.Second)
	}
	if err != nil {
		var ae *api.APIError
		if errors.As(err, &ae) && ae.Status == 422 {
			var refused struct {
				Error    string        `json:"error"`
				Problems []planProblem `json:"problems"`
				Skipped  []planProblem `json:"skipped"`
			}
			_ = json.Unmarshal([]byte(ae.Body), &refused)
			render.Error("Refused: " + refused.Error)
			printProblems("Problems", refused.Problems)
			fmt.Println()
			return errors.New("the run was refused")
		}
		return friendly(err)
	}
	if wantJSON() && !watch {
		return printJSON(acc)
	}
	if acc.Replayed || status == 200 {
		render.Info(fmt.Sprintf("Same Idempotency-Key as an earlier run: run %s (%s), nothing rendered again", acc.RunID, acc.Status))
	} else {
		render.Success(fmt.Sprintf("Run started: %s — %d node(s): %s", acc.RunID, len(acc.Plan), strings.Join(acc.Plan, " → ")))
	}
	fmt.Fprintf(os.Stderr, "  %sIdempotency-Key:%s %s\n", render.Dim, render.Reset, key)
	printProblems("Skipped", acc.Skipped)
	if !watch {
		fmt.Fprintf(os.Stderr, "  Follow it: arcanflows studio run %s --watch   or   arcanflows studio runs %s\n", short(flowID), short(flowID))
		return nil
	}
	return watchRun(client, flowID, acc.RunID, interval, timeout, download)
}

func watchRun(client *api.Client, flowID, runID string, interval, timeout time.Duration, download string) error {
	if interval < time.Second {
		interval = time.Second
	}
	deadline := time.Now().Add(timeout)
	done := map[string]bool{}
	var run studioRun
	first := true
	for {
		if err := client.Get("/api/v1/studio/flows/"+flowID+"/run", &run); err != nil {
			var ae *api.APIError
			if errors.As(err, &ae) && ae.Status == 404 {
				return errors.New("no run on this flow")
			}
			return friendly(err)
		}
		if runID != "" && run.ID != runID && first {
			fmt.Fprintf(os.Stderr, "%s  the flow's latest run is %s, not %s; following the latest%s\n", render.Dim, short(run.ID), short(runID), render.Reset)
		}
		first = false
		remaining := map[string]bool{}
		for _, id := range run.Remaining {
			remaining[id] = true
		}
		running := map[string]bool{}
		for _, id := range run.Running {
			running[id] = true
		}
		failed := map[string]bool{}
		for _, id := range run.FailedNodes {
			failed[id] = true
		}
		for _, id := range run.Plan {
			if done[id] || remaining[id] || running[id] {
				continue
			}
			done[id] = true
			mark := render.Green + "✓" + render.Reset
			if failed[id] {
				mark = render.Red + "✗" + render.Reset
			}
			fmt.Printf("  %s  %s  %s%d/%d%s\n", clockNow(), mark+" "+id, render.Dim, len(done), len(run.Plan), render.Reset)
		}
		switch run.Status {
		case "completed", "failed", "cancelled":
			return finishRun(client, flowID, &run, download)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("still %s after %s; the run continues — see 'arcanflows studio runs %s'", run.Status, timeout, short(flowID))
		}
		time.Sleep(interval)
	}
}

func clockNow() string {
	return render.Dim + time.Now().Format("15:04:05") + render.Reset
}

// finishRun prints the run's outcome and the result assets (URLs; downloaded
// when dir is set). Results are the plan's terminal nodes' active assets.
func finishRun(client *api.Client, flowID string, run *studioRun, dir string) error {
	switch run.Status {
	case "completed":
		fmt.Printf("\n  %s%sRendered%s %d node(s), %s\n", render.Green, render.Bold, render.Reset, len(run.Plan), usd(run.CostUSD))
	case "failed":
		fmt.Printf("\n  %s%sFailed%s — node(s) %s, %s spent\n", render.Red, render.Bold, render.Reset, strings.Join(run.FailedNodes, ", "), usd(run.CostUSD))
	default:
		fmt.Printf("\n  %s%s%s%s, %s spent\n", render.Yellow, render.Bold, run.Status, render.Reset, usd(run.CostUSD))
	}
	st, err := getFlowState(client, flowID)
	if err != nil {
		return err
	}
	active := map[string]string{}
	for _, ns := range st.NodeState {
		if ns.IsActive && ns.AssetID != "" {
			active[ns.NodeID] = ns.AssetID
		}
	}
	outputs := terminalNodes(run.Plan, graphEdges(st.Flow.Graph))
	printed := false
	for _, nodeID := range outputs {
		assetID, ok := active[nodeID]
		if !ok {
			continue
		}
		var a studioAsset
		if err := client.Get("/api/v1/studio/assets/"+assetID, &a); err != nil {
			continue
		}
		if !printed {
			fmt.Printf("\n  %sResults:%s\n", render.Bold, render.Reset)
			printed = true
		}
		desc := a.Kind
		if a.Format != "" {
			desc += "/" + a.Format
		}
		if a.DurationS > 0 {
			desc += fmt.Sprintf(" %.1fs", a.DurationS)
		}
		fmt.Printf("    %s  %s  %s\n", nodeID, desc, a.URL)
		if dir != "" && a.Kind != "text" {
			if err := downloadAsset(client, a, filepath.Join(dir, "")); err != nil {
				return err
			}
		}
		if a.Kind == "text" && a.Text != "" {
			fmt.Printf("      %s\n", truncate(strings.ReplaceAll(a.Text, "\n", " "), 200))
		}
	}
	fmt.Println()
	if run.Status != "completed" {
		return fmt.Errorf("run %s", run.Status)
	}
	return nil
}

// ---- runs, cancel

func runStudioRuns(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	flowID, err := resolveFlow(client, args[0])
	if err != nil {
		return err
	}
	last, _ := cmd.Flags().GetInt("last")
	var runs []studioRun
	if err := client.Get(fmt.Sprintf("/api/v1/studio/flows/%s/runs?limit=%d", flowID, last), &runs); err != nil {
		return friendly(err)
	}
	if wantJSON() {
		return printJSON(runs)
	}
	if len(runs) == 0 {
		render.Info("This flow has not run yet.")
		return nil
	}
	for _, r := range runs {
		dur := ""
		if r.FinishedAt != "" {
			if a, err1 := time.Parse(time.RFC3339Nano, r.CreatedAt); err1 == nil {
				if b, err2 := time.Parse(time.RFC3339Nano, r.FinishedAt); err2 == nil {
					dur = b.Sub(a).Round(time.Second).String()
				}
			}
		}
		fmt.Printf("\n  %s  %s  %s  %s %s\n", short(r.ID), colorStatus(r.Status), clock(r.CreatedAt), usd(r.CostUSD), render.Dim+dur+render.Reset)
		var rows [][]string
		for _, n := range r.Nodes {
			rows = append(rows, []string{"    " + n.NodeID, n.NodeType, colorStatus(n.Status), fmt.Sprintf("%.1fs", float64(n.LatencyMs)/1000), truncate(n.Error, 60)})
		}
		if len(rows) > 0 {
			render.Table([]string{"    Node", "Type", "Result", "Time", "Error"}, rows)
		}
	}
	fmt.Println()
	return nil
}

func runStudioCancel(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	flowID, err := resolveFlow(client, args[0])
	if err != nil {
		return err
	}
	if err := client.Post("/api/v1/studio/flows/"+flowID+"/cancel", nil, nil); err != nil {
		var ae *api.APIError
		if errors.As(err, &ae) && ae.Status == 409 {
			return errors.New("no run in progress on this flow")
		}
		return friendly(err)
	}
	render.Success("Run cancelled; nodes already rendered keep their results")
	return nil
}

// ---- assets

func runStudioAssetsList(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	kind, _ := cmd.Flags().GetString("kind")
	limit, _ := cmd.Flags().GetInt("limit")
	offset, _ := cmd.Flags().GetInt("offset")
	path := fmt.Sprintf("/api/v1/studio/assets?limit=%d&offset=%d", limit, offset)
	if kind != "" {
		path += "&kind=" + kind
	}
	var out struct {
		Assets []studioAsset `json:"assets"`
		Count  int           `json:"count"`
	}
	if err := client.Get(path, &out); err != nil {
		return friendly(err)
	}
	if wantJSON() {
		return printJSON(out.Assets)
	}
	if len(out.Assets) == 0 {
		render.Info("No assets.")
		return nil
	}
	var rows [][]string
	for _, a := range out.Assets {
		dims := ""
		if a.Width > 0 {
			dims = fmt.Sprintf("%dx%d", a.Width, a.Height)
		}
		if a.DurationS > 0 {
			dims = strings.TrimSpace(dims + fmt.Sprintf(" %.1fs", a.DurationS))
		}
		rows = append(rows, []string{short(a.ID), a.Kind, a.Format, dims, humanBytes(a.SizeBytes), a.Source, clock(a.CreatedAt)})
	}
	render.Table([]string{"ID", "Kind", "Format", "Size", "Bytes", "Source", "Created"}, rows)
	fmt.Fprintf(os.Stderr, "\n%s%d of %d assets%s\n", render.Dim, len(out.Assets), out.Count, render.Reset)
	return nil
}

func resolveAsset(client *api.Client, arg string) (string, error) {
	if isUUID(arg) {
		return arg, nil
	}
	var out struct {
		Assets []studioAsset `json:"assets"`
	}
	if err := client.Get("/api/v1/studio/assets?limit=200", &out); err != nil {
		return "", friendly(err)
	}
	var hits []string
	for _, a := range out.Assets {
		if strings.HasPrefix(strings.ToLower(a.ID), strings.ToLower(arg)) {
			hits = append(hits, a.ID)
		}
	}
	if len(hits) == 1 {
		return hits[0], nil
	}
	return "", fmt.Errorf("%q matches %d of the latest 200 assets — give the full id", arg, len(hits))
}

func runStudioAssetsGet(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	id, err := resolveAsset(client, args[0])
	if err != nil {
		return err
	}
	var a studioAsset
	if err := client.Get("/api/v1/studio/assets/"+id, &a); err != nil {
		return friendly(err)
	}
	if wantJSON() {
		return printJSON(a)
	}
	fmt.Printf("\n  %sAsset:%s   %s\n", render.Dim, render.Reset, a.ID)
	fmt.Printf("  %sKind:%s    %s %s\n", render.Dim, render.Reset, a.Kind, a.Format)
	if a.Width > 0 {
		fmt.Printf("  %sSize:%s    %dx%d\n", render.Dim, render.Reset, a.Width, a.Height)
	}
	if a.DurationS > 0 {
		fmt.Printf("  %sLength:%s  %.1fs\n", render.Dim, render.Reset, a.DurationS)
	}
	if a.SizeBytes > 0 {
		fmt.Printf("  %sBytes:%s   %s\n", render.Dim, render.Reset, humanBytes(a.SizeBytes))
	}
	fmt.Printf("  %sSource:%s  %s\n", render.Dim, render.Reset, a.Source)
	if a.URL != "" {
		fmt.Printf("  %sURL:%s     %s\n", render.Dim, render.Reset, a.URL)
	}
	if a.Text != "" {
		fmt.Printf("\n%s\n", a.Text)
	}
	fmt.Println()
	return nil
}

func downloadAsset(client *api.Client, a studioAsset, target string) error {
	name, data, err := client.Download("/api/v1/studio/assets/" + a.ID + "/download")
	if err != nil {
		return friendly(err)
	}
	if name == "" {
		name = a.ID
		if a.Format != "" {
			name += "." + a.Format
		}
	}
	if target == "" {
		target = filepath.Base(name)
	} else if fi, err := os.Stat(target); (err == nil && fi.IsDir()) || strings.HasSuffix(target, string(os.PathSeparator)) || filepath.Ext(target) == "" && target != "" && !strings.Contains(filepath.Base(target), ".") {
		if err := os.MkdirAll(target, 0o755); err != nil {
			return err
		}
		target = filepath.Join(target, filepath.Base(name))
	}
	if err := os.WriteFile(target, data, 0o644); err != nil {
		return err
	}
	fmt.Printf("  %s↓%s %s (%s)\n", render.Green, render.Reset, target, humanBytes(int64(len(data))))
	return nil
}

func runStudioAssetsDownload(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	id, err := resolveAsset(client, args[0])
	if err != nil {
		return err
	}
	var a studioAsset
	if err := client.Get("/api/v1/studio/assets/"+id, &a); err != nil {
		return friendly(err)
	}
	if a.Kind == "text" {
		return errors.New("a text asset has no file; read it with 'arcanflows studio assets get'")
	}
	out, _ := cmd.Flags().GetString("output")
	return downloadAsset(client, a, out)
}

func runStudioUpload(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	f, err := os.Open(args[0])
	if err != nil {
		return err
	}
	defer f.Close()
	spinner := render.NewSpinner("Uploading...")
	spinner.Start()
	var a studioAsset
	err = client.Upload("/api/v1/studio/assets/upload", args[0], f, &a)
	spinner.Stop()
	if err != nil {
		return friendly(err)
	}
	if wantJSON() {
		return printJSON(a)
	}
	render.Success(fmt.Sprintf("Uploaded %s asset %s", a.Kind, a.ID))
	fmt.Fprintf(os.Stderr, "  Use it in a flow as an upload node, or as image_url / audio_url: %s\n", a.URL)
	return nil
}
