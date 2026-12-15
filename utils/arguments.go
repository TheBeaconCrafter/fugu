package utils

import (
	"slices"
	"strings"

	"github.com/buildkite/shellwords"
	"github.com/spf13/cast"
)

type StringReplaceFunc func(str string, key string, value any) string

var PlainReplace = func(str string, key string, value any) string {
	return strings.ReplaceAll(str, key, cast.ToString(value))
}

// ShellReplace replaces a token in a server's start command. It inserts the value as plain text,
// like PufferPanel did before it started shell-quoting values (upstream 2b4c01ce):
//
//   - host servers run the command as bash -c '${PUFFERPANEL_SERVER_COMMAND}', an unquoted
//     expansion that splits on whitespace but never parses quotes, ";", "$(...)" or redirects.
//     Quoting a value only left literal quote characters in the arguments: an empty variable
//     became a "" argument that java tried to load as its main class.
//   - docker servers split the command with SplitArguments (shell words, no shell), so quotes
//     inside a value still group words there.
//
// Neither path runs the command through a full shell parse, so shell syntax in a value only ever
// reaches the program as literal arguments. TestShellReplaceArgv runs both paths.
var ShellReplace = PlainReplace

func ReplaceTokens(msg string, mapping map[string]any, function StringReplaceFunc) string {
	if function == nil {
		function = PlainReplace
	}

	newmsg := msg
	for key, value := range mapping {
		newmsg = function(newmsg, "${"+key+"}", value)
	}
	return newmsg
}

func ReplaceTokensInArr(msg []string, mapping map[string]any) []string {
	newarr := make([]string, len(msg))
	for index, element := range msg {
		newarr[index] = ReplaceTokens(element, mapping, PlainReplace)
	}
	return newarr
}

func ReplaceTokensInMap(msg map[string]string, mapping map[string]any) map[string]string {
	newarr := make(map[string]string, len(msg))
	for index, element := range msg {
		newarr[index] = ReplaceTokens(element, mapping, PlainReplace)
	}
	return newarr
}

func SplitArguments(source string) (cmd string, arguments []string) {
	parts, _ := shellwords.Split(source)

	if len(parts) == 0 {
		return "", []string{}
	} else if len(parts) == 1 {
		return parts[0], []string{}
	}
	parts = slices.DeleteFunc(parts, func(s string) bool {
		return s == "" || s == "\"\""
	})

	return parts[0], parts[1:]
}

func SplitArgumentsLegacy(source string) (cmd string, arguments []string) {
	if source == "" {
		return "", []string{}
	}

	results := []string{""}

	skip := false //if this is set, the next char is always added to the current string
	inQuote := false
	for _, v := range source {
		if skip {
			skip = false
			results[len(results)-1] += string(v)
			continue
		}
		switch v {
		case '\\':
			{
				skip = true
			}
		case '"':
			{
				inQuote = !inQuote
			}
		case ' ':
			{
				if inQuote {
					results[len(results)-1] += string(v)
				} else {
					results = append(results, "")
				}
			}
		default:
			results[len(results)-1] += string(v)
		}
	}

	//remove any "empty" items
	i := 0 // output index
	for _, x := range results {
		if x != "" {

			results[i] = x
			i++
		}
	}
	results = results[:i]

	cmd = results[0]
	arguments = results[1:]
	return
}

func MergeArguments(arguments []string) string {
	var result string
	for _, v := range arguments {
		if result != "" {
			result += " "
		}
		if strings.Contains(v, " ") && !strings.HasPrefix(v, "\"") {
			result += "\"" + v + "\""
		} else {
			result += v
		}
	}
	return result
}
