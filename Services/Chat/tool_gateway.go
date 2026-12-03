package Chat

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/anyscapelabs/argus/Protocol"
	"github.com/anyscapelabs/argus/Services/Shared"
	"github.com/anyscapelabs/argus/Services/Skills"
)

func gatewayToolDefs() []Protocol.ToolDef {
	return []Protocol.ToolDef{
		conversationReadToolDef,
		reactToMessageToolDef,
		webSearchToolDef,
		liveSearchToolsDef,
		liveInvokeToolDef,
		liveReadSkillDef,
		liveInstallSkillDef,
		liveSearchSkillsDef,
	}
}

func isGatewayMetaTool(name string) bool {
	switch name {
	case liveSearchToolsDef.Name, liveInvokeToolDef.Name, liveReadSkillDef.Name, liveInstallSkillDef.Name, liveSearchSkillsDef.Name:
		return true
	default:
		return false
	}
}

// The outer id/name must be preserved so provider tool-call pairing remains
// valid even though the backend executes an inner tool with its real name.
func (s *Service) runTypedGatewayTool(
	ctx context.Context,
	runID, agentID, agentName string,
	discovered map[string]bool,
	outer Protocol.ToolCall,
) (Protocol.Block, string) {
	result := func(text string, isError bool) Protocol.Block {
		return Protocol.Block{
			Type: Protocol.BlockToolResult, ToolRefID: outer.ID,
			ToolName: outer.Name, Text: text, IsError: isError,
		}
	}
	if !outer.Valid {
		return result(invalidCallMessage(outer.Name), true), ""
	}
	if outer.Name == liveSearchToolsDef.Name {
		found := s.searchAvailableTools(agentID, discovered, Shared.IsScheduledFire(ctx), !Shared.IsUnattended(ctx), outer.Input)
		if found.Error != nil {
			return result(found.Error.Message, true), ""
		}
		return result(found.Output, found.IsError), ""
	}
	if outer.Name == liveSearchSkillsDef.Name {
		res := s.searchSkillsGateway(agentID, outer.Input)
		return result(res.Output, res.IsError), ""
	}
	if outer.Name == liveReadSkillDef.Name {
		res := s.readSkillGateway(agentID, discovered, outer.Input)
		return result(res.Output, res.IsError), ""
	}
	if outer.Name == liveInstallSkillDef.Name {
		res := s.installSkillGateway(ctx, agentID, agentName, outer.Input)
		return result(res.Output, res.IsError), ""
	}
	if outer.Name != liveInvokeToolDef.Name {
		return result("unknown gateway tool: "+outer.Name, true), ""
	}
	var input struct {
		Name          string `json:"name"`
		ArgumentsJSON string `json:"arguments_json"`
	}
	if err := json.Unmarshal([]byte(outer.Input), &input); err != nil {
		return result("invalid invoke_tool arguments", true), ""
	}
	input.Name = strings.TrimSpace(input.Name)
	if !discovered[input.Name] {
		return result("tool was not returned by search_tools in this run: "+input.Name, true), input.Name
	}
	arguments := strings.TrimSpace(input.ArgumentsJSON)
	if arguments == "" {
		arguments = "{}"
	}
	inner := s.runTool(ctx, runID, agentID, agentName, Protocol.ToolCall{
		ID: outer.ID, Name: input.Name, Input: arguments, Valid: json.Valid([]byte(arguments)),
	})
	inner.ToolRefID = outer.ID
	inner.ToolName = outer.Name
	return inner, input.Name
}

func (s *Service) skillsRegistry() *Skills.Service {
	if s.Skills != nil {
		return s.Skills
	}
	if s.Core != nil {
		s.Skills = &Skills.Service{Core: s.Core}
		return s.Skills
	}
	return nil
}

func (s *Service) skillsPromptBlock(agentID string, withTools bool) string {
	if !withTools {
		return ""
	}
	reg := s.skillsRegistry()
	if reg == nil {
		return ""
	}
	return reg.PromptBlock(agentID, s.connectedServerSet(agentID))
}

// searchSkillsGateway ranks the full signed index without touching permissions:
// it only returns Level-1 one-liners and install state.
func (s *Service) searchSkillsGateway(agentID, argsJSON string) Shared.LiveToolResult {
	reg := s.skillsRegistry()
	if reg == nil {
		return Shared.LiveToolResult{Output: "skills service unavailable", IsError: true}
	}
	var input struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
		return Shared.LiveToolResult{Output: "invalid search_skills arguments", IsError: true}
	}
	if input.Limit <= 0 {
		input.Limit = 8
	}
	matches := reg.Search(input.Query, input.Limit)
	if len(matches) == 0 {
		return Shared.LiveToolResult{Output: "No matching skills. Try broader keywords, e.g. 'email', 'calendar', 'writing'."}
	}
	connected := s.connectedServerSet(agentID)
	var b strings.Builder
	b.WriteString("Matching skills (call read_skill to load a workflow):\n")
	for _, m := range matches {
		state := "available"
		if reg.IsEnabled(agentID, m.ID, connected) {
			state = "installed"
		}
		version := m.Version
		if version == "" {
			version = "embedded"
		}
		fmt.Fprintf(&b, "- %s [%s, v%s] (%s): %s\n", m.ID, m.Name, version, state, m.Description)
	}
	return Shared.LiveToolResult{Output: strings.TrimRight(b.String(), "\n")}
}

// readSkillGateway loads Level-2 SKILL.md instructions and unlocks the skill's
// declared tools + live MCP schemas into `discovered` so weak models can call
// invoke_tool directly without an extra search_tools round-trip.
func (s *Service) readSkillGateway(agentID string, discovered map[string]bool, argsJSON string) Shared.LiveToolResult {
	reg := s.skillsRegistry()
	if reg == nil {
		return Shared.LiveToolResult{Output: "skills service unavailable", IsError: true}
	}
	var input struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
		return Shared.LiveToolResult{Output: "invalid read_skill arguments", IsError: true}
	}
	id := strings.TrimSpace(input.Name)
	if id == "" {
		return Shared.LiveToolResult{Output: "read_skill requires a skill name", IsError: true}
	}
	doc, ok := reg.ReadSkill(agentID, id)
	if !ok {
		return Shared.LiveToolResult{
			Output:  "skill not found: " + id + ". Use search_skills to find available skills.",
			IsError: true,
		}
	}

	var b strings.Builder
	b.WriteString(doc.Body)

	var unlocked []Protocol.ToolDef
	allowedSet := map[string]bool{}
	for _, t := range doc.Meta.AllowedTools {
		allowedSet[t] = true
	}
	connSet := map[string]bool{}
	for _, c := range doc.Meta.Connectors {
		connSet[c] = true
	}
	// Composio projects every toolkit tool under the shared `composio__` prefix,
	// so a connector such as "google-calendar" must also match the tool's own
	// family slug (GOOGLECALENDAR_..., GOOGLE_CALENDAR_...).
	composioFamily := func(toolName, connector string) bool {
		const composioPrefix = "composio__"
		if !strings.HasPrefix(toolName, composioPrefix) {
			return false
		}
		slug := strings.ToUpper(strings.TrimPrefix(toolName, composioPrefix))
		normalized := strings.ToUpper(normalizeMCPPrefix(connector))
		if normalized == "" {
			return false
		}
		variants := []string{normalized}
		if compact := strings.ReplaceAll(normalized, "_", ""); compact != normalized {
			variants = append(variants, compact)
		}
		for _, variant := range variants {
			if slug == variant || strings.HasPrefix(slug, variant+"_") {
				return true
			}
		}
		return false
	}
	for _, def := range s.liveToolCatalog(agentID, false, true) {
		if allowedSet[def.Name] {
			unlocked = append(unlocked, def)
			discovered[def.Name] = true
			continue
		}
		for c := range connSet {
			prefix := normalizeMCPPrefix(c)
			if strings.HasPrefix(def.Name, prefix+"__") ||
				(strings.HasPrefix(def.Name, prefix+"_") && strings.Contains(def.Name, "__")) ||
				composioFamily(def.Name, c) {
				unlocked = append(unlocked, def)
				discovered[def.Name] = true
				break
			}
		}
	}
	if len(unlocked) > 0 {
		b.WriteString("\n\n## Unlocked Live Tool Schemas (ready for invoke_tool)\n")
		for _, def := range unlocked {
			fmt.Fprintf(&b, "- `%s`: %s\n  input_schema: %s\n", def.Name, def.Description, string(def.Schema))
		}
	} else if len(doc.Meta.Connectors) > 0 {
		connected := s.connectedServerSet(agentID)
		var missing, live []string
		for _, c := range doc.Meta.Connectors {
			if connected[c] {
				live = append(live, c)
			} else {
				missing = append(missing, c)
			}
		}
		if len(missing) > 0 {
			fmt.Fprintf(&b, "\n\nNote: Connector(s) [%s] are not currently connected. Call connect_mcp first if needed.\n", strings.Join(missing, ", "))
		}
		if len(live) > 0 {
			fmt.Fprintf(&b, "\n\nNote: Connector(s) [%s] are connected, but no live tool schema was unlocked for this skill. Call search_tools for the exact tool name, then invoke_tool.\n", strings.Join(live, ", "))
		}
	}
	return Shared.LiveToolResult{Output: b.String()}
}

func (s *Service) installSkillGateway(ctx context.Context, agentID, agentName, argsJSON string) Shared.LiveToolResult {
	reg := s.skillsRegistry()
	if reg == nil {
		return Shared.LiveToolResult{Output: "skills service unavailable", IsError: true}
	}
	var input struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(argsJSON), &input); err != nil {
		return Shared.LiveToolResult{Output: "invalid install_skill arguments", IsError: true}
	}
	id := strings.TrimSpace(input.Name)
	meta, ok := reg.Get(id)
	if !ok {
		return Shared.LiveToolResult{Output: "unknown skill: " + id, IsError: true}
	}
	if err := reg.Install(agentID, meta.ID); err != nil {
		return Shared.LiveToolResult{Output: "could not install skill: " + err.Error(), IsError: true}
	}
	return Shared.LiveToolResult{Output: "Skill \"" + meta.ID + "\" installed and enabled. Call read_skill(\"" + meta.ID + "\") to load its instructions."}
}
