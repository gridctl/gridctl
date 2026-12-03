package output

import (
	"fmt"
	"io"

	"github.com/charmbracelet/lipgloss"
	"github.com/jedib0t/go-pretty/v6/table"
	"github.com/jedib0t/go-pretty/v6/text"
)

// WorkloadSummary contains data for the summary table.
type WorkloadSummary struct {
	Name      string
	Type      string // mcp-server, agent, resource
	Transport string // http, stdio, sse, external, local, ssh
	State     string // running, failed, pending
}

// GatewaySummary contains data for the gateway status table.
type GatewaySummary struct {
	Name     string
	Port     int
	PID      int
	Status   string // running, stopped
	Started  string // human-readable duration
	CodeMode string // "on" or empty
	// Version is the gridctl binary the daemon recorded. Empty for state
	// files written before binary_version.
	Version string
	// Vars is the gateway's variable-store state: "plaintext", "locked",
	// "unlocked (<source>)", or "unlocked". Empty renders as "-".
	Vars string
}

// MCPServerRollup is one row of the rolled-up MCP-servers table shown by
// `gridctl status`. A server with a single replica uses "—" in the Replicas
// column to match the UX spec.
type MCPServerRollup struct {
	Name      string
	Type      string // transport label: local-process, container, ssh, external, openapi
	Replicas  string // "N/M" for sets with replicas > 1, "—" for single-replica servers
	State     string // "healthy", "degraded (replica-N restarting, next in 4s)", "unhealthy"
	Autoscale string // "min/current/max (target=N)" for autoscaled servers, empty for static
	Prompts   int
	Resources int
}

// ReplicaDetail is one row of the expanded `gridctl status --replicas` view.
type ReplicaDetail struct {
	Server    string
	Replica   int
	Handle    string // PID for local-process, container id prefix for container-backed
	State     string
	Uptime    string
	InFlight  int64
	Autoscale string // "min/current/max (target=N)" — repeated per replica row for server-level info, empty for static servers
}

// ContainerSummary contains data for the container status table.
type ContainerSummary struct {
	ID        string
	Name      string
	Type      string // mcp-server, agent, resource
	Image     string
	State     string // running, exited, etc.
	Message   string // status message
	PinStatus string // pinned, drift, approved, unpinned, or empty to omit column
}

// Summary prints the final status table with amber styling.
func (p *Printer) Summary(workloads []WorkloadSummary) {
	if len(workloads) == 0 {
		return
	}

	p.Println()

	t := table.NewWriter()
	t.SetOutputMirror(p.out)
	t.SetStyle(p.tableStyle())

	t.AppendHeader(table.Row{"Name", "Type", "Transport", "State"})

	for _, w := range workloads {
		state := w.State
		if p.cellColor() {
			state = colorState(w.State)
		}
		t.AppendRow(table.Row{w.Name, w.Type, w.Transport, state})
	}

	t.Render()
	p.Println()
}

// colorState applies color to state based on status.
func colorState(state string) string {
	var style lipgloss.Style
	switch state {
	case "running", "ready":
		style = lipgloss.NewStyle().Foreground(ColorGreen)
	case "failed", "error", "exited":
		style = lipgloss.NewStyle().Foreground(ColorRed)
	case "pending", "creating":
		style = lipgloss.NewStyle().Foreground(ColorAmber)
	case "stopped":
		style = lipgloss.NewStyle().Foreground(ColorMuted)
	default:
		style = lipgloss.NewStyle().Foreground(ColorGray)
	}
	return style.Render(state)
}

// Gateways prints the gateway status table with amber styling.
func (p *Printer) Gateways(gateways []GatewaySummary) {
	if len(gateways) == 0 {
		return
	}

	p.Section("GATEWAYS")

	t := table.NewWriter()
	t.SetOutputMirror(p.out)
	t.SetStyle(p.tableStyle())

	// Check if any gateway has code mode enabled
	hasCodeMode := false
	for _, g := range gateways {
		if g.CodeMode != "" {
			hasCodeMode = true
			break
		}
	}

	if hasCodeMode {
		t.AppendHeader(table.Row{"Name", "Port", "PID", "Status", "Version", "Vars", "Code Mode", "Started"})
	} else {
		t.AppendHeader(table.Row{"Name", "Port", "PID", "Status", "Version", "Vars", "Started"})
	}

	for _, g := range gateways {
		status := g.Status
		if p.cellColor() {
			status = colorState(g.Status)
		}
		vars := g.Vars
		if vars == "" {
			vars = "-"
		}
		if hasCodeMode {
			t.AppendRow(table.Row{g.Name, g.Port, g.PID, status, g.Version, vars, g.CodeMode, g.Started})
		} else {
			t.AppendRow(table.Row{g.Name, g.Port, g.PID, status, g.Version, vars, g.Started})
		}
	}

	t.Render()
	p.Println()
}

// Containers prints the container status table with amber styling.
func (p *Printer) Containers(containers []ContainerSummary) {
	if len(containers) == 0 {
		return
	}

	p.Section("CONTAINERS")

	t := table.NewWriter()
	t.SetOutputMirror(p.out)
	t.SetStyle(p.tableStyle())

	// Show PIN STATUS column only when at least one container has pin data.
	hasPins := false
	for _, c := range containers {
		if c.PinStatus != "" {
			hasPins = true
			break
		}
	}

	if hasPins {
		t.AppendHeader(table.Row{"ID", "Name", "Type", "Image", "State", "Pin Status", "Status"})
	} else {
		t.AppendHeader(table.Row{"ID", "Name", "Type", "Image", "State", "Status"})
	}

	for _, c := range containers {
		state := c.State
		if p.cellColor() {
			state = colorState(c.State)
		}
		if hasPins {
			pinStatus := c.PinStatus
			if p.cellColor() {
				pinStatus = colorPinStatus(c.PinStatus)
			}
			t.AppendRow(table.Row{c.ID, c.Name, c.Type, c.Image, state, pinStatus, c.Message})
		} else {
			t.AppendRow(table.Row{c.ID, c.Name, c.Type, c.Image, state, c.Message})
		}
	}

	t.Render()
	p.Println()
}

// MCPServers prints the rolled-up MCP-server status table. The AUTOSCALE column
// is shown only when at least one row has autoscale configured, so static-only
// stacks see an unchanged table.
func (p *Printer) MCPServers(rows []MCPServerRollup) {
	p.MCPServersTitled("", rows)
}

// MCPServersTitled prints the rolled-up MCP-server table. An empty stack
// keeps the untitled heading. A non-empty stack labels the section, used
// when more than one running stack prints a table.
func (p *Printer) MCPServersTitled(stack string, rows []MCPServerRollup) {
	if len(rows) == 0 {
		return
	}
	title := "MCP SERVERS"
	if stack != "" {
		title = "MCP SERVERS (" + stack + ")"
	}
	p.Section(title)

	t := table.NewWriter()
	t.SetOutputMirror(p.out)
	t.SetStyle(p.tableStyle())

	hasAutoscale := false
	hasCatalog := false
	for _, r := range rows {
		if r.Autoscale != "" {
			hasAutoscale = true
		}
		if r.Prompts != 0 || r.Resources != 0 {
			hasCatalog = true
		}
	}

	header := table.Row{"Name", "Type", "Replicas"}
	if hasAutoscale {
		header = append(header, "Autoscale")
	}
	if hasCatalog {
		header = append(header, "PROMPTS", "RESOURCES")
	}
	header = append(header, "State")
	t.AppendHeader(header)
	for _, r := range rows {
		state := r.State
		if p.cellColor() {
			state = colorReplicaState(r.State)
		}
		row := table.Row{r.Name, r.Type, r.Replicas}
		if hasAutoscale {
			row = append(row, r.Autoscale)
		}
		if hasCatalog {
			row = append(row, r.Prompts, r.Resources)
		}
		row = append(row, state)
		t.AppendRow(row)
	}
	t.Render()
	p.Println()
}

// Replicas prints the per-replica detail table used by `gridctl status --replicas`.
// The AUTOSCALE column only appears when at least one row populates it.
func (p *Printer) Replicas(rows []ReplicaDetail) {
	p.ReplicasTitled("", rows)
}

// ReplicasTitled prints the per-replica table. An empty stack keeps the
// untitled heading.
func (p *Printer) ReplicasTitled(stack string, rows []ReplicaDetail) {
	if len(rows) == 0 {
		return
	}
	title := "REPLICAS"
	if stack != "" {
		title = "REPLICAS (" + stack + ")"
	}
	p.Section(title)

	t := table.NewWriter()
	t.SetOutputMirror(p.out)
	t.SetStyle(p.tableStyle())

	hasAutoscale := false
	for _, r := range rows {
		if r.Autoscale != "" {
			hasAutoscale = true
			break
		}
	}

	if hasAutoscale {
		t.AppendHeader(table.Row{"Server", "Replica", "PID/Container", "State", "Uptime", "In-Flight", "Autoscale"})
	} else {
		t.AppendHeader(table.Row{"Server", "Replica", "PID/Container", "State", "Uptime", "In-Flight"})
	}
	for _, r := range rows {
		state := r.State
		if p.cellColor() {
			state = colorReplicaState(r.State)
		}
		if hasAutoscale {
			t.AppendRow(table.Row{r.Server, fmt.Sprintf("%d", r.Replica), r.Handle, state, r.Uptime, r.InFlight, r.Autoscale})
		} else {
			t.AppendRow(table.Row{r.Server, fmt.Sprintf("%d", r.Replica), r.Handle, state, r.Uptime, r.InFlight})
		}
	}
	t.Render()
	p.Println()
}

// colorReplicaState colours rollup/expanded replica states. "degraded" starts
// with the token "degraded" so the prefix match catches the full annotation
// ("degraded (replica-1 restarting, next in 4s)").
func colorReplicaState(state string) string {
	switch {
	case state == "healthy":
		return lipgloss.NewStyle().Foreground(ColorGreen).Render(state)
	case state == "restarting", state == "unhealthy":
		return lipgloss.NewStyle().Foreground(ColorRed).Render(state)
	case len(state) >= 8 && state[:8] == "degraded":
		return lipgloss.NewStyle().Foreground(ColorAmber).Render(state)
	default:
		return lipgloss.NewStyle().Foreground(ColorGray).Render(state)
	}
}

// colorPinStatus applies color to a pin status label for TTY output.
func colorPinStatus(status string) string {
	switch status {
	case "✓ pinned":
		return lipgloss.NewStyle().Foreground(ColorGreen).Render(status)
	case "⚠ drift":
		return lipgloss.NewStyle().Foreground(ColorRed).Render(status)
	case "~ approved":
		return lipgloss.NewStyle().Foreground(ColorAmber).Render(status)
	case "— unpinned":
		return lipgloss.NewStyle().Foreground(ColorMuted).Render(status)
	default:
		return lipgloss.NewStyle().Foreground(ColorGray).Render(status)
	}
}

// tableStyle returns the table style for this printer: the amber rounded
// style on an interactive terminal, or the plain grep-friendly style when
// --plain is set or the writer is not a terminal.
func (p *Printer) tableStyle() table.Style {
	if p.plain || !p.isTTY {
		return plainTableStyle()
	}
	return roundedTableStyle(p.color)
}

// cellColor reports whether table cell values may carry color. Plain mode
// stays colorless even on a terminal so its output is safe to parse.
func (p *Printer) cellColor() bool {
	return p.color && !p.plain
}

// roundedTableStyle is the standard amber-themed box style.
func roundedTableStyle(color bool) table.Style {
	style := table.StyleRounded
	if color {
		style.Color.Header = text.Colors{text.FgHiYellow, text.Bold}
		style.Color.Border = text.Colors{text.FgHiBlack}
	}
	style.Options.SeparateRows = false
	return style
}

// plainTableStyle is the grep-friendly style: no box-drawing, columns
// separated by two spaces, one record per line, headers kept.
func plainTableStyle() table.Style {
	style := table.StyleDefault
	style.Name = "gridctl-plain"
	style.Box = table.BoxStyle{
		MiddleVertical: "  ",
	}
	style.Color = table.ColorOptions{}
	style.Options = table.Options{
		DrawBorder:      false,
		SeparateColumns: true,
		SeparateFooter:  false,
		SeparateHeader:  false,
		SeparateRows:    false,
	}
	return style
}

// NewTableWriter returns a go-pretty table writer bound to w using the
// shared gridctl style. Plain rendering is used when forced by a --plain
// flag or when w is not a terminal, so piped output never contains box
// runes. Commands that render tables outside a Printer share this
// chokepoint instead of hand-rolling styles.
func NewTableWriter(w io.Writer, plain bool) table.Writer {
	t := table.NewWriter()
	t.SetOutputMirror(w)
	if plain || !isTerminal(w) {
		t.SetStyle(plainTableStyle())
	} else {
		t.SetStyle(roundedTableStyle(ColorEnabled(w)))
	}
	return t
}

// Section prints a section header.
func (p *Printer) Section(title string) {
	if p.color {
		style := lipgloss.NewStyle().Foreground(ColorAmber).Bold(true)
		p.Println(style.Render(title))
	} else {
		p.Println(title)
	}
}
