package cmd

// arcanflows teams — a team of agents from the terminal (PROPOSAL-148 S5, R13):
// list and inspect teams, propose and create one, give a goal and follow it,
// answer the manager's question, approve a held action, download what the
// team produced, run a recipe. Works with a session or a workspace API key.

import (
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

var teamsCmd = &cobra.Command{
	Use:   "teams",
	Short: "Work with teams of agents: goals, answers, approvals, files, recipes",
	Long: `A team is a manager agent, its members and a reviewer. Give it a goal and
follow the goal to its delivery — from a session or a workspace API key
(scopes agents.read, agents.execute; agents.create to make teams).

Examples:
  arcanflows teams list
  arcanflows teams goal give "Market research" "Compare three CRM vendors" --watch
  arcanflows teams goal watch "Market research" 3f9a --download ./out
  arcanflows teams goal answer "Market research" 3f9a "Vendors A, B and C"
  arcanflows teams recipes run "Market research" weekly --input topic=pricing`,
}

var teamsListCmd = &cobra.Command{Use: "list", Short: "List the workspace's teams", RunE: runTeamsList}
var teamsGetCmd = &cobra.Command{Use: "get <team>", Short: "Show a team: members, roles, tools, delegation", Args: cobra.ExactArgs(1), RunE: runTeamsGet}
var teamsProposeCmd = &cobra.Command{
	Use:   "propose <purpose>",
	Short: "Ask the platform to propose a team for a purpose (nothing is created)",
	Args:  cobra.MinimumNArgs(1),
	RunE:  runTeamsPropose,
}
var teamsCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a team with its agents, from a proposal (--from) or a spec file (--file)",
	Long: `Create a team in one call. Either describe its purpose and let the platform
propose the roles, or give the roles yourself in a JSON file with the shape
POST /api/v1/teams takes ({name, description, roles[], budget_usd, ...}).

Examples:
  arcanflows teams create --from "Research the market for a product and write a brief"
  arcanflows teams create --file team.json`,
	RunE: runTeamsCreate,
}
var teamsDeleteCmd = &cobra.Command{Use: "delete <team>", Short: "Delete a team (its agents stay)", Args: cobra.ExactArgs(1), RunE: runTeamsDelete}

var goalCmd = &cobra.Command{Use: "goal", Short: "Give, follow, answer, approve and stop goals"}
var goalGiveCmd = &cobra.Command{
	Use:   "give <team> <goal>",
	Short: "Give the team a goal (runs in the background)",
	Args:  cobra.MinimumNArgs(2),
	RunE:  runGoalGive,
}
var goalListCmd = &cobra.Command{Use: "list <team>", Short: "The team's goals, newest first", Args: cobra.ExactArgs(1), RunE: runGoalList}
var goalGetCmd = &cobra.Command{Use: "get <team> <goal>", Short: "A goal with its tasks, files, verdicts and approvals", Args: cobra.ExactArgs(2), RunE: runGoalGet}
var goalWatchCmd = &cobra.Command{
	Use:   "watch <team> <goal>",
	Short: "Follow a goal until it waits for you or ends; prints the question or the delivery",
	Long: `Polls the goal and prints each event as it happens. Stops when the team asks
a question or holds an action for approval (exit 0, with the command to
answer), or when the goal completes (exit 0), fails or is stopped (exit 1).
With --download, the files the team produced are saved to that directory.`,
	Args: cobra.ExactArgs(2),
	RunE: runGoalWatch,
}
var goalAnswerCmd = &cobra.Command{Use: "answer <team> <goal> <answer>", Short: "Answer the manager's question", Args: cobra.MinimumNArgs(3), RunE: runGoalAnswer}
var goalApproveCmd = &cobra.Command{Use: "approve <team> <goal> <approval>", Short: "Let a held action run", Args: cobra.ExactArgs(3), RunE: runGoalDecide("approve")}
var goalDenyCmd = &cobra.Command{Use: "deny <team> <goal> <approval>", Short: "Tell the team not to do a held action", Args: cobra.ExactArgs(3), RunE: runGoalDecide("deny")}
var goalStopCmd = &cobra.Command{Use: "stop <team> <goal>", Short: "Stop a running goal", Args: cobra.ExactArgs(2), RunE: runGoalStop}
var goalFilesCmd = &cobra.Command{Use: "files <team> <goal>", Short: "List the files a goal produced; --download saves them", Args: cobra.ExactArgs(2), RunE: runGoalFiles}

var recipesCmd = &cobra.Command{Use: "recipes", Aliases: []string{"playbooks"}, Short: "A team's recipes: a completed goal's plan, re-run with inputs"}
var recipesListCmd = &cobra.Command{Use: "list <team>", Short: "The team's recipes", Args: cobra.ExactArgs(1), RunE: runRecipesList}
var recipesSaveCmd = &cobra.Command{Use: "save <team> <goal>", Short: "Save a completed goal's plan as a recipe", Args: cobra.ExactArgs(2), RunE: runRecipesSave}
var recipesRunCmd = &cobra.Command{
	Use:   "run <team> <recipe>",
	Short: "Run a recipe with inputs (starts a goal)",
	Args:  cobra.ExactArgs(2),
	RunE:  runRecipesRun,
}

func init() {
	teamsCreateCmd.Flags().String("from", "", "purpose of the team: the platform proposes the roles, then creates them")
	teamsCreateCmd.Flags().String("file", "", "JSON file with the team spec (name, description, roles[], budget_usd, budget_minutes, approvals_required)")
	teamsCreateCmd.Flags().String("name", "", "team name (overrides the proposal's or the file's)")
	teamsCreateCmd.Flags().Float64("budget-usd", 0, "default budget per goal, USD")
	teamsCreateCmd.Flags().Int("budget-minutes", 0, "default time limit per goal, minutes")

	goalGiveCmd.Flags().String("acceptance", "", "acceptance criteria the reviewer checks")
	goalGiveCmd.Flags().Float64("budget-usd", 0, "budget for this goal, USD (default: the team's)")
	goalGiveCmd.Flags().Int("budget-minutes", 0, "time limit for this goal, minutes (default: the team's)")
	goalGiveCmd.Flags().Bool("watch", false, "follow the goal after starting it")
	goalGiveCmd.Flags().String("download", "", "with --watch: save the delivered files to this directory")
	goalWatchCmd.Flags().String("download", "", "save the delivered files to this directory")
	goalWatchCmd.Flags().Duration("interval", 5*time.Second, "polling interval")
	goalWatchCmd.Flags().Duration("timeout", 2*time.Hour, "give up after this long (the goal keeps running)")
	goalAnswerCmd.Flags().Bool("watch", false, "follow the goal after answering")
	goalAnswerCmd.Flags().String("download", "", "with --watch: save the delivered files to this directory")
	goalApproveCmd.Flags().Bool("watch", false, "follow the goal after deciding")
	goalDenyCmd.Flags().Bool("watch", false, "follow the goal after deciding")
	goalListCmd.Flags().Int("last", 20, "how many goals")
	goalFilesCmd.Flags().String("download", "", "save the files to this directory")

	recipesSaveCmd.Flags().String("name", "", "recipe name (required)")
	recipesSaveCmd.Flags().String("description", "", "what the recipe is for")
	recipesSaveCmd.Flags().StringArray("input", nil, "an input the recipe takes, name=description (repeatable)")
	recipesRunCmd.Flags().StringArray("input", nil, "input value, name=value (repeatable)")
	recipesRunCmd.Flags().Float64("budget-usd", 0, "budget for this run, USD")
	recipesRunCmd.Flags().Bool("watch", false, "follow the goal the recipe starts")
	recipesRunCmd.Flags().String("download", "", "with --watch: save the delivered files to this directory")

	goalCmd.AddCommand(goalGiveCmd, goalListCmd, goalGetCmd, goalWatchCmd, goalAnswerCmd, goalApproveCmd, goalDenyCmd, goalStopCmd, goalFilesCmd)
	recipesCmd.AddCommand(recipesListCmd, recipesSaveCmd, recipesRunCmd)
	teamsCmd.AddCommand(teamsListCmd, teamsGetCmd, teamsProposeCmd, teamsCreateCmd, teamsDeleteCmd, goalCmd, recipesCmd)
	rootCmd.AddCommand(teamsCmd)
}

// ---- shapes (the fields the CLI shows; the API carries more)

type teamCard struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Status      string    `json:"status"`
	ManagerID   string    `json:"manager_id,omitempty"`
	Members     []string  `json:"members"`
	Goals       int       `json:"goals"`
	LastGoal    *teamGoal `json:"last_goal,omitempty"`
	CreatedAt   string    `json:"created_at"`
}

type teamGoal struct {
	ID                 string  `json:"id"`
	CollaborationID    string  `json:"collaboration_id"`
	Goal               string  `json:"goal"`
	AcceptanceCriteria string  `json:"acceptance_criteria,omitempty"`
	Status             string  `json:"status"`
	StopReason         string  `json:"stop_reason,omitempty"`
	Origin             string  `json:"origin"`
	BudgetUSD          float64 `json:"budget_usd"`
	BudgetMinutes      int     `json:"budget_minutes"`
	CostUSD            float64 `json:"cost_usd"`
	ResultSummary      string  `json:"result_summary,omitempty"`
	PlaybookID         string  `json:"playbook_id,omitempty"`
	ReviewRounds       int     `json:"review_rounds"`
	Accepted           *bool   `json:"accepted,omitempty"`
	EndedBy            string  `json:"ended_by,omitempty"`
	PendingQuestion    string  `json:"pending_question,omitempty"`
	StartedAt          string  `json:"started_at"`
	FinishedAt         string  `json:"finished_at,omitempty"`
}

type teamArtifact struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	URL         string `json:"url,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	SizeBytes   int64  `json:"size_bytes,omitempty"`
	DownloadURL string `json:"download_url,omitempty"`
}

type teamApproval struct {
	ID       string `json:"id"`
	TaskKey  string `json:"task_key,omitempty"`
	ToolName string `json:"tool_name"`
	Kind     string `json:"kind"`
	Summary  string `json:"summary"`
	Status   string `json:"status"`
}

type teamGoalDetail struct {
	teamGoal
	Tasks []struct {
		Key          string  `json:"key"`
		Title        string  `json:"title"`
		AssigneeName string  `json:"assignee_name,omitempty"`
		Status       string  `json:"status"`
		Attempts     int     `json:"attempts"`
		CostUSD      float64 `json:"cost_usd"`
		Error        string  `json:"error,omitempty"`
	} `json:"tasks"`
	Artifacts []teamArtifact `json:"artifacts"`
	Verdicts  []struct {
		Round    int      `json:"round"`
		Accepted bool     `json:"accepted"`
		Missing  []string `json:"missing"`
		Wrong    []string `json:"wrong"`
		Notes    string   `json:"notes,omitempty"`
	} `json:"verdicts"`
	Approvals []teamApproval `json:"approvals"`
	Events    []struct {
		Kind      string                 `json:"kind"`
		Detail    map[string]interface{} `json:"detail"`
		CreatedAt string                 `json:"created_at"`
	} `json:"events"`
}

// ---- resolution: a team or a goal may be named by id, id prefix or (teams) name

func isUUID(s string) bool {
	return len(s) == 36 && strings.Count(s, "-") == 4
}

func listTeams(client *api.Client) ([]teamCard, error) {
	var out struct {
		Teams []teamCard `json:"teams"`
	}
	if err := client.Get("/api/v1/teams", &out); err != nil {
		return nil, friendly(err)
	}
	return out.Teams, nil
}

// pickTeam finds one team by id, id prefix, or name (exact, then prefix,
// case-insensitive). It is pure so it can be tested.
func pickTeam(teams []teamCard, arg string) (teamCard, error) {
	a := strings.ToLower(strings.TrimSpace(arg))
	var exact, prefix []teamCard
	for _, t := range teams {
		id := strings.ToLower(t.ID)
		name := strings.ToLower(t.Name)
		switch {
		case id == a || name == a:
			exact = append(exact, t)
		case strings.HasPrefix(id, a) || strings.HasPrefix(name, a):
			prefix = append(prefix, t)
		}
	}
	for _, set := range [][]teamCard{exact, prefix} {
		if len(set) == 1 {
			return set[0], nil
		}
		if len(set) > 1 {
			names := make([]string, 0, len(set))
			for _, t := range set {
				names = append(names, fmt.Sprintf("%s (%s)", t.Name, short(t.ID)))
			}
			return teamCard{}, fmt.Errorf("%q matches several teams: %s — give the id", arg, strings.Join(names, ", "))
		}
	}
	return teamCard{}, fmt.Errorf("no team named or identified by %q — see 'arcanflows teams list'", arg)
}

func resolveTeam(client *api.Client, arg string) (string, error) {
	if isUUID(arg) {
		return arg, nil
	}
	teams, err := listTeams(client)
	if err != nil {
		return "", err
	}
	t, err := pickTeam(teams, arg)
	return t.ID, err
}

func resolveGoal(client *api.Client, teamID, arg string) (string, error) {
	if isUUID(arg) {
		return arg, nil
	}
	var out struct {
		Goals []teamGoal `json:"goals"`
	}
	if err := client.Get("/api/v1/collaborations/"+teamID+"/goals", &out); err != nil {
		return "", friendly(err)
	}
	var hits []string
	for _, g := range out.Goals {
		if strings.HasPrefix(strings.ToLower(g.ID), strings.ToLower(arg)) {
			hits = append(hits, g.ID)
		}
	}
	if len(hits) == 1 {
		return hits[0], nil
	}
	if len(hits) > 1 {
		return "", fmt.Errorf("%q matches %d goals — give more of the id", arg, len(hits))
	}
	return "", fmt.Errorf("no goal starting with %q on this team — see 'arcanflows teams goal list'", arg)
}

// friendly turns an API error into the sentence a person should read.
func friendly(err error) error {
	var ae *api.APIError
	if errors.As(err, &ae) {
		return errors.New(ae.Friendly())
	}
	return err
}

func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func wantJSON() bool {
	format, _ := rootCmd.Flags().GetString("format")
	return format == "json"
}

func colorStatus(s string) string {
	switch s {
	case "completed", "success", "accepted", "approved", "active":
		return render.Green + s + render.Reset
	case "failed", "stopped", "denied", "rejected":
		return render.Red + s + render.Reset
	case "waiting", "pending":
		return render.Yellow + s + render.Reset
	case "running", "planning", "rendering":
		return render.Cyan + s + render.Reset
	}
	return s
}

func usd(v float64) string { return fmt.Sprintf("$%.2f", v) }

func humanBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
	case n > 0:
		return fmt.Sprintf("%d B", n)
	}
	return ""
}

func clock(ts string) string {
	if len(ts) >= 19 {
		return strings.Replace(ts[:19], "T", " ", 1)
	}
	return ts
}

// kv parses "name=value" pairs from --input flags.
func kv(pairs []string) (map[string]string, error) {
	out := map[string]string{}
	for _, p := range pairs {
		i := strings.Index(p, "=")
		if i <= 0 {
			return nil, fmt.Errorf("--input wants name=value, got %q", p)
		}
		out[strings.TrimSpace(p[:i])] = strings.TrimSpace(p[i+1:])
	}
	return out, nil
}

// ---- teams

func runTeamsList(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	teams, err := listTeams(client)
	if err != nil {
		return err
	}
	if wantJSON() {
		return printJSON(teams)
	}
	if len(teams) == 0 {
		render.Info("No teams yet. Create one: arcanflows teams create --from \"<purpose>\"")
		return nil
	}
	var rows [][]string
	for _, t := range teams {
		last := ""
		if t.LastGoal != nil {
			last = colorStatus(t.LastGoal.Status) + " " + render.Dim + truncate(t.LastGoal.Goal, 40) + render.Reset
		}
		rows = append(rows, []string{short(t.ID), t.Name, colorStatus(t.Status), fmt.Sprintf("%d", len(t.Members)), fmt.Sprintf("%d", t.Goals), last})
	}
	render.Table([]string{"ID", "Name", "Status", "Members", "Goals", "Last goal"}, rows)
	fmt.Fprintf(os.Stderr, "\n%s%d teams%s\n", render.Dim, len(teams), render.Reset)
	return nil
}

func runTeamsGet(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	teamID, err := resolveTeam(client, args[0])
	if err != nil {
		return err
	}
	var d struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Status   string `json:"status"`
		Pattern  string `json:"pattern"`
		MaxDepth int    `json:"max_depth"`
		Members  []struct {
			AgentID     string   `json:"agent_id"`
			Name        string   `json:"name"`
			Role        string   `json:"role"`
			Model       string   `json:"model,omitempty"`
			Tools       []string `json:"tools"`
			DelegatesTo []string `json:"delegates_to"`
		} `json:"members"`
	}
	if err := client.Get("/api/v1/collaborations/"+teamID+"/team", &d); err != nil {
		return friendly(err)
	}
	if wantJSON() {
		return printJSON(d)
	}
	names := map[string]string{}
	for _, m := range d.Members {
		names[m.AgentID] = m.Name
	}
	fmt.Printf("\n  %sTeam:%s     %s\n", render.Dim, render.Reset, d.Name)
	fmt.Printf("  %sID:%s       %s\n", render.Dim, render.Reset, d.ID)
	fmt.Printf("  %sStatus:%s   %s\n", render.Dim, render.Reset, colorStatus(d.Status))
	if d.Pattern != "" {
		fmt.Printf("  %sPattern:%s  %s (depth %d)\n\n", render.Dim, render.Reset, d.Pattern, d.MaxDepth)
	} else {
		fmt.Println()
	}
	var rows [][]string
	for _, m := range d.Members {
		var del []string
		for _, id := range m.DelegatesTo {
			if n, ok := names[id]; ok {
				del = append(del, n)
			} else {
				del = append(del, short(id))
			}
		}
		rows = append(rows, []string{m.Name, m.Role, m.Model, fmt.Sprintf("%d", len(m.Tools)), strings.Join(del, ", ")})
	}
	render.Table([]string{"Member", "Role", "Model", "Tools", "Delegates to"}, rows)
	fmt.Println()
	return nil
}

type teamProposal struct {
	Name    string `json:"name"`
	Summary string `json:"summary"`
	Roles   []struct {
		Key          string   `json:"key"`
		Title        string   `json:"title"`
		Role         string   `json:"role"`
		Description  string   `json:"description"`
		Instructions string   `json:"instructions"`
		ToolIDs      []string `json:"tool_ids"`
		TableIDs     []string `json:"table_ids"`
		DelegatesTo  []string `json:"delegates_to"`
	} `json:"roles"`
	Model string `json:"model,omitempty"`
}

func proposeTeam(client *api.Client, purpose string) (*teamProposal, error) {
	spinner := render.NewSpinner("Proposing a team...")
	spinner.Start()
	var p teamProposal
	err := client.Post("/api/v1/teams/propose", map[string]string{"purpose": purpose}, &p)
	spinner.Stop()
	if err != nil {
		return nil, friendly(err)
	}
	return &p, nil
}

func printProposal(p *teamProposal) {
	fmt.Printf("\n  %s%s%s — %s\n\n", render.Bold, p.Name, render.Reset, p.Summary)
	var rows [][]string
	for _, r := range p.Roles {
		rows = append(rows, []string{r.Key, r.Title, r.Role, truncate(r.Description, 60), strings.Join(r.DelegatesTo, ", ")})
	}
	render.Table([]string{"Key", "Title", "Role", "Description", "Delegates to"}, rows)
	fmt.Println()
}

func runTeamsPropose(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	p, err := proposeTeam(client, strings.Join(args, " "))
	if err != nil {
		return err
	}
	if wantJSON() {
		return printJSON(p)
	}
	printProposal(p)
	render.Info("Nothing was created. Create it: arcanflows teams create --from \"<the same purpose>\", or save this as JSON (-o json) and edit it for --file.")
	return nil
}

func runTeamsCreate(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	from, _ := cmd.Flags().GetString("from")
	file, _ := cmd.Flags().GetString("file")
	name, _ := cmd.Flags().GetString("name")
	budget, _ := cmd.Flags().GetFloat64("budget-usd")
	minutes, _ := cmd.Flags().GetInt("budget-minutes")
	if (from == "") == (file == "") {
		return errors.New("give exactly one of --from \"<purpose>\" or --file team.json")
	}
	body := map[string]interface{}{}
	if file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			return fmt.Errorf("reading %s: %w", file, err)
		}
		if err := json.Unmarshal(data, &body); err != nil {
			return fmt.Errorf("%s is not the JSON POST /api/v1/teams takes: %w", file, err)
		}
	} else {
		p, err := proposeTeam(client, from)
		if err != nil {
			return err
		}
		if !wantJSON() {
			printProposal(p)
		}
		body["name"] = p.Name
		body["description"] = p.Summary
		body["roles"] = p.Roles
	}
	if name != "" {
		body["name"] = name
	}
	if budget > 0 {
		body["budget_usd"] = budget
	}
	if minutes > 0 {
		body["budget_minutes"] = minutes
	}
	spinner := render.NewSpinner("Creating the team and its agents...")
	spinner.Start()
	var out struct {
		TeamID string `json:"team_id"`
		Name   string `json:"name"`
		Agents []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"agents"`
		Notes []string `json:"notes"`
	}
	err := client.Post("/api/v1/teams", body, &out)
	spinner.Stop()
	if err != nil {
		return friendly(err)
	}
	if wantJSON() {
		return printJSON(out)
	}
	render.Success(fmt.Sprintf("Team %q created (%s) with %d agents", out.Name, out.TeamID, len(out.Agents)))
	for _, a := range out.Agents {
		fmt.Printf("    %s%s%s  %s\n", render.Dim, short(a.ID), render.Reset, a.Name)
	}
	for _, n := range out.Notes {
		render.Info(n)
	}
	fmt.Fprintf(os.Stderr, "\n  Give it a goal: arcanflows teams goal give %s \"<goal>\" --watch\n", short(out.TeamID))
	return nil
}

func runTeamsDelete(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	teamID, err := resolveTeam(client, args[0])
	if err != nil {
		return err
	}
	if !render.Confirm(fmt.Sprintf("Delete team %s? Its agents stay.", short(teamID))) {
		return nil
	}
	if err := client.Delete("/api/v1/collaborations/" + teamID); err != nil {
		return friendly(err)
	}
	render.Success("Team deleted")
	return nil
}

// ---- goals

func getGoal(client *api.Client, teamID, goalID string) (*teamGoalDetail, error) {
	var g teamGoalDetail
	if err := client.Get("/api/v1/collaborations/"+teamID+"/goals/"+goalID, &g); err != nil {
		return nil, friendly(err)
	}
	return &g, nil
}

func runGoalGive(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	teamID, err := resolveTeam(client, args[0])
	if err != nil {
		return err
	}
	acceptance, _ := cmd.Flags().GetString("acceptance")
	budget, _ := cmd.Flags().GetFloat64("budget-usd")
	minutes, _ := cmd.Flags().GetInt("budget-minutes")
	watch, _ := cmd.Flags().GetBool("watch")
	download, _ := cmd.Flags().GetString("download")
	body := map[string]interface{}{"goal": strings.Join(args[1:], " ")}
	if acceptance != "" {
		body["acceptance_criteria"] = acceptance
	}
	if budget > 0 {
		body["budget_usd"] = budget
	}
	if minutes > 0 {
		body["budget_minutes"] = minutes
	}
	var g teamGoal
	if err := client.Post("/api/v1/collaborations/"+teamID+"/goals", body, &g); err != nil {
		return friendly(err)
	}
	if wantJSON() && !watch {
		return printJSON(g)
	}
	render.Success(fmt.Sprintf("Goal started: %s (budget %s, %d min)", g.ID, usd(g.BudgetUSD), g.BudgetMinutes))
	if !watch {
		fmt.Fprintf(os.Stderr, "  Follow it: arcanflows teams goal watch %s %s\n", short(teamID), short(g.ID))
		return nil
	}
	return watchGoal(client, teamID, g.ID, 5*time.Second, 2*time.Hour, download)
}

func runGoalList(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	teamID, err := resolveTeam(client, args[0])
	if err != nil {
		return err
	}
	last, _ := cmd.Flags().GetInt("last")
	var out struct {
		Goals []teamGoal `json:"goals"`
	}
	if err := client.Get("/api/v1/collaborations/"+teamID+"/goals", &out); err != nil {
		return friendly(err)
	}
	goals := out.Goals
	if last > 0 && len(goals) > last {
		goals = goals[:last]
	}
	if wantJSON() {
		return printJSON(goals)
	}
	if len(goals) == 0 {
		render.Info("No goals yet. Give one: arcanflows teams goal give <team> \"<goal>\"")
		return nil
	}
	var rows [][]string
	for _, g := range goals {
		rows = append(rows, []string{short(g.ID), colorStatus(g.Status), g.Origin, usd(g.CostUSD), clock(g.StartedAt), truncate(g.Goal, 60)})
	}
	render.Table([]string{"ID", "Status", "Origin", "Cost", "Started", "Goal"}, rows)
	return nil
}

func printGoal(g *teamGoalDetail) {
	fmt.Printf("\n  %sGoal:%s      %s\n", render.Dim, render.Reset, g.Goal)
	fmt.Printf("  %sID:%s        %s\n", render.Dim, render.Reset, g.ID)
	status := colorStatus(g.Status)
	if g.StopReason != "" {
		status += render.Dim + " (" + g.StopReason + ")" + render.Reset
	}
	fmt.Printf("  %sStatus:%s    %s\n", render.Dim, render.Reset, status)
	fmt.Printf("  %sOrigin:%s    %s\n", render.Dim, render.Reset, g.Origin)
	fmt.Printf("  %sBudget:%s    %s, %d min   %sspent%s %s\n", render.Dim, render.Reset, usd(g.BudgetUSD), g.BudgetMinutes, render.Dim, render.Reset, usd(g.CostUSD))
	if g.AcceptanceCriteria != "" {
		fmt.Printf("  %sAccept:%s    %s\n", render.Dim, render.Reset, g.AcceptanceCriteria)
	}
	if len(g.Tasks) > 0 {
		fmt.Println()
		var rows [][]string
		for _, t := range g.Tasks {
			rows = append(rows, []string{t.Key, truncate(t.Title, 50), t.AssigneeName, colorStatus(t.Status), usd(t.CostUSD)})
		}
		render.Table([]string{"Task", "Title", "Assignee", "Status", "Cost"}, rows)
	}
	if len(g.Verdicts) > 0 {
		fmt.Println()
		for _, v := range g.Verdicts {
			verdict := render.Green + "accepted" + render.Reset
			if !v.Accepted {
				verdict = render.Red + "rejected" + render.Reset
			}
			fmt.Printf("  %sReview %d:%s %s", render.Dim, v.Round, render.Reset, verdict)
			if len(v.Missing) > 0 {
				fmt.Printf("  missing: %s", strings.Join(v.Missing, "; "))
			}
			if len(v.Wrong) > 0 {
				fmt.Printf("  wrong: %s", strings.Join(v.Wrong, "; "))
			}
			fmt.Println()
		}
	}
	printWaiting(g)
	if g.ResultSummary != "" {
		fmt.Printf("\n  %sResult%s (ended by %s):\n\n", render.Bold, render.Reset, g.EndedBy)
		for _, line := range strings.Split(strings.TrimSpace(g.ResultSummary), "\n") {
			fmt.Printf("    %s\n", line)
		}
	}
	if len(g.Artifacts) > 0 {
		fmt.Printf("\n  %sFiles:%s\n", render.Bold, render.Reset)
		printFiles(g.Artifacts)
	}
	fmt.Println()
}

func printFiles(files []teamArtifact) {
	var rows [][]string
	for _, f := range files {
		rows = append(rows, []string{short(f.ID), f.Name, f.ContentType, humanBytes(f.SizeBytes)})
	}
	render.Table([]string{"ID", "Name", "Type", "Size"}, rows)
}

// printWaiting prints what the team is waiting for and how to answer it.
func printWaiting(g *teamGoalDetail) {
	if g.Status != "waiting" {
		return
	}
	team, goal := short(g.CollaborationID), short(g.ID)
	if g.PendingQuestion != "" {
		fmt.Printf("\n  %s%sThe manager asks:%s %s\n", render.Yellow, render.Bold, render.Reset, g.PendingQuestion)
		fmt.Printf("  %sAnswer:%s arcanflows teams goal answer %s %s \"<your answer>\" --watch\n", render.Dim, render.Reset, team, goal)
	}
	for _, a := range g.Approvals {
		if a.Status != "pending" {
			continue
		}
		fmt.Printf("\n  %s%sApproval needed:%s %s — %s\n", render.Yellow, render.Bold, render.Reset, a.ToolName, a.Summary)
		fmt.Printf("  %sDecide:%s arcanflows teams goal approve %s %s %s   (or deny)\n", render.Dim, render.Reset, team, goal, short(a.ID))
	}
}

func runGoalGet(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	teamID, err := resolveTeam(client, args[0])
	if err != nil {
		return err
	}
	goalID, err := resolveGoal(client, teamID, args[1])
	if err != nil {
		return err
	}
	g, err := getGoal(client, teamID, goalID)
	if err != nil {
		return err
	}
	if wantJSON() {
		return printJSON(g)
	}
	printGoal(g)
	return nil
}

func runGoalWatch(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	teamID, err := resolveTeam(client, args[0])
	if err != nil {
		return err
	}
	goalID, err := resolveGoal(client, teamID, args[1])
	if err != nil {
		return err
	}
	download, _ := cmd.Flags().GetString("download")
	interval, _ := cmd.Flags().GetDuration("interval")
	timeout, _ := cmd.Flags().GetDuration("timeout")
	return watchGoal(client, teamID, goalID, interval, timeout, download)
}

// eventLine renders one goal event for the watch stream.
func eventLine(kind string, detail map[string]interface{}) string {
	get := func(k string) string {
		if v, ok := detail[k]; ok && v != nil {
			return fmt.Sprint(v)
		}
		return ""
	}
	switch kind {
	case "planned":
		return fmt.Sprintf("plan ready: %s tasks", get("tasks"))
	case "task_started", "task_completed", "task_failed", "task_retry", "task_cancelled":
		who := get("assignee")
		if who == "" {
			who = get("assignee_name")
		}
		s := strings.TrimPrefix(kind, "task_") + " " + get("key")
		if t := get("title"); t != "" {
			s += " — " + truncate(t, 60)
		}
		if who != "" {
			s += " (" + who + ")"
		}
		if e := get("error"); e != "" {
			s += ": " + truncate(e, 80)
		}
		return s
	case "review":
		if get("accepted") == "true" {
			return "review: accepted"
		}
		return "review: rejected — " + truncate(get("missing")+" "+get("wrong"), 100)
	case "question":
		return "manager asks: " + get("question")
	case "answered":
		return "answered: " + truncate(get("answer"), 80)
	case "approval_requested":
		return "approval needed: " + get("tool_name") + " — " + truncate(get("summary"), 80)
	case "approval_decided":
		return "approval " + get("decision") + ": " + get("tool_name")
	}
	if len(detail) == 0 {
		return kind
	}
	b, _ := json.Marshal(detail)
	return kind + " " + truncate(string(b), 100)
}

func watchGoal(client *api.Client, teamID, goalID string, interval, timeout time.Duration, download string) error {
	if interval < time.Second {
		interval = time.Second
	}
	deadline := time.Now().Add(timeout)
	seen := 0
	fmt.Fprintf(os.Stderr, "%s  watching goal %s (Ctrl-C leaves it running)%s\n", render.Dim, short(goalID), render.Reset)
	for {
		g, err := getGoal(client, teamID, goalID)
		if err != nil {
			return err
		}
		for ; seen < len(g.Events); seen++ {
			e := g.Events[seen]
			fmt.Printf("  %s%s%s  %s\n", render.Dim, clock(e.CreatedAt)[11:], render.Reset, eventLine(e.Kind, e.Detail))
		}
		switch g.Status {
		case "waiting":
			printWaiting(g)
			fmt.Println()
			return nil
		case "completed":
			fmt.Printf("\n  %s%sDelivered%s by %s after %d review round(s), %s\n", render.Green, render.Bold, render.Reset, g.EndedBy, g.ReviewRounds, usd(g.CostUSD))
			if g.ResultSummary != "" {
				fmt.Println()
				for _, line := range strings.Split(strings.TrimSpace(g.ResultSummary), "\n") {
					fmt.Printf("    %s\n", line)
				}
			}
			if len(g.Artifacts) > 0 {
				fmt.Printf("\n  %sFiles:%s\n", render.Bold, render.Reset)
				printFiles(g.Artifacts)
				if download != "" {
					return downloadFiles(client, teamID, goalID, g.Artifacts, download)
				}
				fmt.Fprintf(os.Stderr, "  %sDownload:%s arcanflows teams goal files %s %s --download ./out\n", render.Dim, render.Reset, short(teamID), short(goalID))
			}
			fmt.Println()
			return nil
		case "failed", "stopped":
			reason := g.StopReason
			if reason == "" {
				reason = g.EndedBy
			}
			fmt.Printf("\n  %s%s%s %s — %s\n\n", render.Red, render.Bold, g.Status, render.Reset, reason)
			return fmt.Errorf("goal %s %s", short(goalID), g.Status)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("still %s after %s; the goal keeps running — watch again later", g.Status, timeout)
		}
		time.Sleep(interval)
	}
}

func downloadFiles(client *api.Client, teamID, goalID string, files []teamArtifact, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, f := range files {
		name, data, err := client.Download("/api/v1/collaborations/" + teamID + "/goals/" + goalID + "/files/" + f.ID)
		if err != nil {
			return fmt.Errorf("%s: %w", f.Name, friendly(err))
		}
		if name == "" {
			name = f.Name
		}
		if name == "" {
			name = f.ID
		}
		target := filepath.Join(dir, filepath.Base(name))
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return err
		}
		fmt.Printf("  %s↓%s %s (%s)\n", render.Green, render.Reset, target, humanBytes(int64(len(data))))
	}
	fmt.Println()
	return nil
}

func runGoalAnswer(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	teamID, err := resolveTeam(client, args[0])
	if err != nil {
		return err
	}
	goalID, err := resolveGoal(client, teamID, args[1])
	if err != nil {
		return err
	}
	watch, _ := cmd.Flags().GetBool("watch")
	download, _ := cmd.Flags().GetString("download")
	var g teamGoal
	if err := client.Post("/api/v1/collaborations/"+teamID+"/goals/"+goalID+"/answer", map[string]string{"answer": strings.Join(args[2:], " ")}, &g); err != nil {
		return friendly(err)
	}
	render.Success("Answer sent; the team continues")
	if watch {
		return watchGoal(client, teamID, goalID, 5*time.Second, 2*time.Hour, download)
	}
	return nil
}

func runGoalDecide(decision string) func(cmd *cobra.Command, args []string) error {
	return func(cmd *cobra.Command, args []string) error {
		client := requireAuth()
		teamID, err := resolveTeam(client, args[0])
		if err != nil {
			return err
		}
		goalID, err := resolveGoal(client, teamID, args[1])
		if err != nil {
			return err
		}
		approvalID := args[2]
		if !isUUID(approvalID) {
			g, err := getGoal(client, teamID, goalID)
			if err != nil {
				return err
			}
			var hits []string
			for _, a := range g.Approvals {
				if strings.HasPrefix(a.ID, approvalID) {
					hits = append(hits, a.ID)
				}
			}
			if len(hits) != 1 {
				return fmt.Errorf("%q matches %d approvals on this goal — see 'arcanflows teams goal get'", approvalID, len(hits))
			}
			approvalID = hits[0]
		}
		watch, _ := cmd.Flags().GetBool("watch")
		if err := client.Post("/api/v1/collaborations/"+teamID+"/goals/"+goalID+"/approvals/"+approvalID, map[string]string{"decision": decision}, nil); err != nil {
			return friendly(err)
		}
		render.Success(fmt.Sprintf("Action %sd", decision))
		if watch {
			return watchGoal(client, teamID, goalID, 5*time.Second, 2*time.Hour, "")
		}
		return nil
	}
}

func runGoalStop(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	teamID, err := resolveTeam(client, args[0])
	if err != nil {
		return err
	}
	goalID, err := resolveGoal(client, teamID, args[1])
	if err != nil {
		return err
	}
	if err := client.Post("/api/v1/collaborations/"+teamID+"/goals/"+goalID+"/stop", nil, nil); err != nil {
		return friendly(err)
	}
	render.Success("Goal stopped")
	return nil
}

func runGoalFiles(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	teamID, err := resolveTeam(client, args[0])
	if err != nil {
		return err
	}
	goalID, err := resolveGoal(client, teamID, args[1])
	if err != nil {
		return err
	}
	g, err := getGoal(client, teamID, goalID)
	if err != nil {
		return err
	}
	if wantJSON() {
		return printJSON(g.Artifacts)
	}
	if len(g.Artifacts) == 0 {
		render.Info("The team produced no files for this goal.")
		return nil
	}
	printFiles(g.Artifacts)
	if dir, _ := cmd.Flags().GetString("download"); dir != "" {
		fmt.Println()
		return downloadFiles(client, teamID, goalID, g.Artifacts, dir)
	}
	return nil
}

// ---- recipes

type teamRecipe struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Inputs      []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Required    bool   `json:"required"`
	} `json:"inputs"`
	Runs       int     `json:"runs"`
	Completed  int     `json:"completed"`
	AvgCostUSD float64 `json:"avg_cost_usd"`
	AvgMinutes float64 `json:"avg_minutes"`
}

func listRecipes(client *api.Client, teamID string) ([]teamRecipe, error) {
	var out struct {
		Playbooks []teamRecipe `json:"playbooks"`
	}
	if err := client.Get("/api/v1/collaborations/"+teamID+"/playbooks", &out); err != nil {
		return nil, friendly(err)
	}
	return out.Playbooks, nil
}

func runRecipesList(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	teamID, err := resolveTeam(client, args[0])
	if err != nil {
		return err
	}
	list, err := listRecipes(client, teamID)
	if err != nil {
		return err
	}
	if wantJSON() {
		return printJSON(list)
	}
	if len(list) == 0 {
		render.Info("No recipes yet. Save a completed goal's plan: arcanflows teams recipes save <team> <goal> --name \"...\"")
		return nil
	}
	var rows [][]string
	for _, r := range list {
		var in []string
		for _, i := range r.Inputs {
			in = append(in, i.Name)
		}
		rows = append(rows, []string{short(r.ID), r.Name, strings.Join(in, ", "), fmt.Sprintf("%d/%d", r.Completed, r.Runs), usd(r.AvgCostUSD), fmt.Sprintf("%.0f min", r.AvgMinutes)})
	}
	render.Table([]string{"ID", "Name", "Inputs", "Done/Runs", "Avg cost", "Avg time"}, rows)
	return nil
}

func runRecipesSave(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	teamID, err := resolveTeam(client, args[0])
	if err != nil {
		return err
	}
	goalID, err := resolveGoal(client, teamID, args[1])
	if err != nil {
		return err
	}
	name, _ := cmd.Flags().GetString("name")
	if name == "" {
		return errors.New("--name is required")
	}
	desc, _ := cmd.Flags().GetString("description")
	inputs, _ := cmd.Flags().GetStringArray("input")
	body := map[string]interface{}{"name": name, "description": desc}
	if len(inputs) > 0 {
		m, err := kv(inputs)
		if err != nil {
			return err
		}
		var list []map[string]interface{}
		for n, d := range m {
			list = append(list, map[string]interface{}{"name": n, "description": d, "required": true})
		}
		body["inputs"] = list
	}
	var r teamRecipe
	if err := client.Post("/api/v1/collaborations/"+teamID+"/goals/"+goalID+"/playbook", body, &r); err != nil {
		return friendly(err)
	}
	render.Success(fmt.Sprintf("Recipe %q saved (%s)", r.Name, r.ID))
	return nil
}

func runRecipesRun(cmd *cobra.Command, args []string) error {
	client := requireAuth()
	teamID, err := resolveTeam(client, args[0])
	if err != nil {
		return err
	}
	recipeID := args[1]
	if !isUUID(recipeID) {
		list, err := listRecipes(client, teamID)
		if err != nil {
			return err
		}
		var hits []teamRecipe
		for _, r := range list {
			if strings.EqualFold(r.Name, recipeID) || strings.HasPrefix(r.ID, recipeID) || strings.HasPrefix(strings.ToLower(r.Name), strings.ToLower(recipeID)) {
				hits = append(hits, r)
			}
		}
		if len(hits) != 1 {
			return fmt.Errorf("%q matches %d recipes — see 'arcanflows teams recipes list'", recipeID, len(hits))
		}
		recipeID = hits[0].ID
	}
	inputs, _ := cmd.Flags().GetStringArray("input")
	m, err := kv(inputs)
	if err != nil {
		return err
	}
	budget, _ := cmd.Flags().GetFloat64("budget-usd")
	watch, _ := cmd.Flags().GetBool("watch")
	download, _ := cmd.Flags().GetString("download")
	body := map[string]interface{}{"inputs": m}
	if budget > 0 {
		body["budget_usd"] = budget
	}
	var g teamGoal
	if err := client.Post("/api/v1/collaborations/"+teamID+"/playbooks/"+recipeID+"/run", body, &g); err != nil {
		return friendly(err)
	}
	if wantJSON() && !watch {
		return printJSON(g)
	}
	render.Success(fmt.Sprintf("Recipe started goal %s", g.ID))
	if watch {
		return watchGoal(client, teamID, g.ID, 5*time.Second, 2*time.Hour, download)
	}
	fmt.Fprintf(os.Stderr, "  Follow it: arcanflows teams goal watch %s %s\n", short(teamID), short(g.ID))
	return nil
}
