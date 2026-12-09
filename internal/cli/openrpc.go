package cli

import (
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/alcubie/delegator/internal/store"
)

const (
	openRPCVersion       = "1.4.1"
	openRPCMetaSchemaURL = "https://raw.githubusercontent.com/open-rpc/meta-schema/master/schema.json"
)

type openRPCDocument struct {
	OpenRPC string          `json:"openrpc"`
	Info    openRPCInfo     `json:"info"`
	Methods []openRPCMethod `json:"methods"`
}

type openRPCInfo struct {
	Title   string `json:"title"`
	Version string `json:"version"`
}

type openRPCMethod struct {
	Deprecated     bool                       `json:"deprecated,omitempty"`
	Name           string                     `json:"name"`
	Summary        string                     `json:"summary,omitempty"`
	Description    string                     `json:"description,omitempty"`
	ParamStructure string                     `json:"paramStructure,omitempty"`
	Params         []openRPCContentDescriptor `json:"params"`
	Result         openRPCContentDescriptor   `json:"result"`
}

type openRPCContentDescriptor struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Schema      map[string]any `json:"schema"`
	Required    bool           `json:"required,omitempty"`
}

// rpcOpenRPC describes the commands that rpcTarget lets a caller use. It is
// made from the Cobra tree, so a new command or flag cannot be absent from
// discovery merely because a second list was not changed.
func rpcOpenRPC(root *cobra.Command) openRPCDocument {
	methods := []openRPCMethod{rpcDiscoveryMethod()}
	if rpcCallable(root) {
		methods = append(methods, rpcOpenRPCMethod("inbox", root))
	}
	rpcVisitCommands(root, func(name string, command *cobra.Command) {
		if rpcCallable(command) {
			methods = append(methods, rpcOpenRPCMethod(name, command))
		}
	})
	sort.Slice(methods, func(i, j int) bool { return methods[i].Name < methods[j].Name })
	return openRPCDocument{
		OpenRPC: openRPCVersion,
		Info:    openRPCInfo{Title: "delegator JSON-RPC API", Version: Version},
		Methods: methods,
	}
}

func rpcDiscoveryMethod() openRPCMethod {
	return openRPCMethod{
		Name:        "rpc.discover",
		Description: "Returns an OpenRPC schema as a description of this service.",
		Params:      []openRPCContentDescriptor{},
		Result: openRPCContentDescriptor{
			Name: "OpenRPC Schema",
			Schema: map[string]any{
				"$ref": openRPCMetaSchemaURL,
			},
		},
	}
}

func rpcOpenRPCMethod(name string, command *cobra.Command) openRPCMethod {
	operation, _ := rpcOperation(command)
	method := openRPCMethod{
		Name:           name,
		Deprecated:     command.Annotations[replacementAnnotation] != "",
		Summary:        command.Short,
		Description:    command.Long,
		ParamStructure: "by-name",
		Params:         []openRPCContentDescriptor{},
		Result: openRPCContentDescriptor{
			Name:   "result",
			Schema: rpcResultSchema(operation),
		},
	}
	if operation == "config.get" {
		method.Result.Description = "The requested setting value. " +
			"Its JSON type depends on the setting and is string, boolean, or null."
	}
	if operation == "project.add" {
		method.Result.Description = "The project, or with the `dry-run` flag an array of the Git commands " +
			"that `init` would run, in order, each as one string."
	}
	if operation == "agents" {
		method.Result.Description = "Every registered agent, in the order of the terminal list, " +
			"including those without their executable on PATH. " +
			"The `all` flag selects what the terminal list shows and leaves this result alone."
	}
	internalResults := map[string]string{
		"run": "This internal supervisor can take a long time while it waits for an agent to finish; " +
			"its successful JSON-RPC result is null.",
		"telemetry-send": "This internal telemetry sender attempts a consent-gated report; " +
			"its successful JSON-RPC result is null.",
	}
	if description, ok := internalResults[operation]; ok {
		method.Result.Description = description
	}
	if operation == "map" {
		method.Result.Description = "The connected dependency graph that contains the ticket. " +
			"The `mermaid` flag selects what the terminal writes and leaves this result alone."
	}
	terminalOnlyResults := map[string]string{
		"search": "Search matches are currently written only as terminal text; " +
			"their structured JSON-RPC result is not yet exposed and is null.",
	}
	if description, ok := terminalOnlyResults[operation]; ok {
		method.Result.Description = description
	}

	minimum, maximum := rpcArgumentBounds(command.Use)
	if operation == "ticket" {
		minimum = 1
	}
	if maximum != 0 {
		use := command.CommandPath()
		if arguments := strings.TrimSpace(strings.TrimPrefix(command.Use, command.Name())); arguments != "" {
			use += " " + arguments
		}
		schema := map[string]any{
			"type": "array",
			"items": map[string]any{
				"type": []string{"string", "number", "boolean", "null"},
			},
			"minItems": minimum,
		}
		if maximum != unboundedArguments {
			schema["maxItems"] = maximum
		}
		method.Params = append(method.Params, openRPCContentDescriptor{
			Name:        "args",
			Description: "The command arguments in the order shown by `" + use + "`.",
			Schema:      schema,
			Required:    minimum > 0,
		})
	}

	var required, optional []openRPCContentDescriptor
	rpcVisitFlags(command, func(flag *pflag.Flag) {
		if flag.Hidden || operation == "edit" && flag.Name == "editor" {
			return
		}
		description := flag.Usage
		if flag.Name == "body-file" {
			description += " Standard input (-) is not available through RPC."
		}
		param := openRPCContentDescriptor{
			Name:        flag.Name,
			Description: description,
			Schema:      rpcFlagSchema(flag),
		}
		if _, param.Required = flag.Annotations[cobra.BashCompOneRequiredFlag]; param.Required {
			required = append(required, param)
		} else {
			optional = append(optional, param)
		}
	})
	// OpenRPC requires every required parameter to precede every optional one.
	if minimum == 0 && len(method.Params) != 0 {
		args := method.Params[0]
		method.Params = append(required, args)
		method.Params = append(method.Params, optional...)
	} else {
		method.Params = append(method.Params, required...)
		method.Params = append(method.Params, optional...)
	}
	return method
}

// rpcResultSchema is the explicit list of command results described by
// discovery. There is deliberately no fallback: a new callable command must
// choose its successful result contract before discovery can describe it.
func rpcResultSchema(operation string) map[string]any {
	switch operation {
	case "accept", "merge", "ticket":
		return ticketIDResultSchema()
	case "agents":
		return agentsResultSchema()
	case "agents.add", "cancel", "depend", "edit", "finish", "move", "pause", "restart", "run", "search", "start",
		"telemetry-send":
		return nullResultSchema()
	case "agents.models":
		return agentModelsResultSchema()
	case "config", "config.list":
		return configListResultSchema()
	case "config.get":
		return configGetResultSchema()
	case "config.set":
		return configSetResultSchema()
	case "inbox":
		return inboxResultSchema()
	case "list":
		return listResultSchema()
	case "map":
		return mapResultSchema()
	case "project.add":
		return projectAddResultSchema()
	case "project.archive", "project.rename", "project.restore":
		return projectResultSchema()
	case "project.list":
		return projectListResultSchema()
	case "show":
		return showResultSchema()
	case "ticket.history":
		return historyResultSchema()
	case "ticket.runs":
		return runsResultSchema()
	case "version":
		return versionResultSchema()
	default:
		return nil
	}
}

// nullResultSchema describes commands whose successful RPC response carries
// no value. JSON-RPC still includes their result member with an explicit null.
func nullResultSchema() map[string]any {
	return map[string]any{"type": "null"}
}

// ticketStatusSchema describes the status field of a ticket wherever a result
// holds one, so a new status reaches every one of them at once.
func ticketStatusSchema() map[string]any {
	return map[string]any{
		"type": "string",
		"enum": []string{
			string(store.Queued), string(store.Running), string(store.Ready),
			string(store.Failed), string(store.Done), string(store.Cancelled),
		},
	}
}

// unboundedArguments is the maximum of a Use form that ends one of its
// arguments in ..., which takes any number of them. Discovery then publishes
// a minItems with no maxItems beside it.
const unboundedArguments = -1

// rpcArgumentBounds reads Cobra's conventional Use form. The JSON-RPC API
// carries positional arguments in one array, because their names are not JSON
// object keys in the command-line API.
func rpcArgumentBounds(use string) (minimum, maximum int) {
	fields := strings.Fields(use)
	unbounded := false
	for i := 1; i < len(fields); i++ {
		field := fields[i]
		if strings.HasPrefix(field, "-") {
			if i+1 < len(fields) && strings.HasPrefix(fields[i+1], "<") {
				i++
			}
			continue
		}
		switch {
		case strings.HasPrefix(field, "<"):
			minimum++
			maximum++
		case strings.HasPrefix(field, "["):
			maximum++
		}
		unbounded = unbounded || strings.HasSuffix(field, "...")
	}
	if unbounded {
		maximum = unboundedArguments
	}
	return minimum, maximum
}

func rpcVisitFlags(command *cobra.Command, visit func(*pflag.Flag)) {
	seen := map[string]bool{}
	for current := command; current != nil; current = current.Parent() {
		current.LocalNonPersistentFlags().VisitAll(func(flag *pflag.Flag) {
			if !seen[flag.Name] {
				seen[flag.Name] = true
				visit(flag)
			}
		})
		current.PersistentFlags().VisitAll(func(flag *pflag.Flag) {
			if !seen[flag.Name] {
				seen[flag.Name] = true
				visit(flag)
			}
		})
	}
}

func rpcFlagSchema(flag *pflag.Flag) map[string]any {
	switch flag.Value.Type() {
	case "bool":
		return map[string]any{"type": "boolean"}
	case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64", "count":
		return map[string]any{"type": "integer"}
	case "float32", "float64":
		return map[string]any{"type": "number"}
	case "intSlice", "int32Slice", "int64Slice", "uintSlice":
		return map[string]any{"type": "array", "items": map[string]any{"type": "integer"}}
	case "float32Slice", "float64Slice":
		return map[string]any{"type": "array", "items": map[string]any{"type": "number"}}
	case "stringSlice", "stringArray":
		return map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	case "mode":
		return map[string]any{"type": "string", "enum": []string{"always", "never", "auto"}}
	default:
		return map[string]any{"type": "string"}
	}
}
