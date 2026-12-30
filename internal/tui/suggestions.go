package tui

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

type suggestion struct {
	token, detail string
}

// These are the skills distributed with the kit, in the same order as cli/tui.py.
var bitrailCommands = []suggestion{
	{"/br-spec", "Planejar a implementação e definir critérios de aceite"},
	{"/br-critic", "Revisar as mudanças com um agente independente"},
	{"/br-ship", "Preparar a entrega e a descrição do PR"},
	{"/br-impact", "Mapear dependências e impacto das mudanças"},
	{"/br-specialize", "Mapear fluxos reais e criar skills locais do projeto"},
	{"/br-init", "Criar AGENTS.md e a memória do projeto"},
}

type suggestionList struct {
	start, end int // rune offsets, as used by textinput.Model
	prefix     string
	items      []suggestion
	selected   int
}

func suggestionKey(token string) string {
	if strings.HasPrefix(token, "@") {
		token = strings.ReplaceAll(token, "_", "-")
	}
	return strings.ToLower(token)
}

func (a *App) promptSuggestions() *suggestionList {
	text := []rune(a.input.Value())
	cursor := a.input.Position()
	start, end := cursor, cursor
	for start > 0 && !unicode.IsSpace(text[start-1]) {
		start--
	}
	if start == cursor || (text[start] != '@' && text[start] != '/') {
		return nil
	}
	for end < len(text) && !unicode.IsSpace(text[end]) {
		end++
	}
	// A marker must begin the word. Leave e-mail addresses, URLs and paths alone.
	if strings.ContainsAny(string(text[start+1:end]), "@/\\:") {
		return nil
	}
	list := &suggestionList{start: start, end: end, prefix: string(text[start:cursor])}
	if text[start] == '/' {
		prefix := strings.ToLower(list.prefix)
		for _, item := range bitrailCommands {
			if strings.HasPrefix(item.token, prefix) {
				list.items = append(list.items, item)
			}
		}
		if len(list.items) == 0 && !strings.HasPrefix(prefix, "/br-") {
			return nil
		}
		return list
	}
	cfg := a.cp.GlobalConfig()
	query := suggestionKey(list.prefix)[1:]
	var prefixes, partial []suggestion
	for _, alias := range cfg.SortedAliases() {
		item := suggestion{"@" + alias, cfg.Projects[alias]}
		name := suggestionKey(item.token)[1:]
		switch {
		case item.token == list.prefix:
			list.items = append([]suggestion{item}, list.items...)
		case name == query:
			list.items = append(list.items, item)
		case strings.HasPrefix(name, query):
			prefixes = append(prefixes, item)
		case strings.Contains(name, query):
			partial = append(partial, item)
		}
	}
	list.items = append(list.items, prefixes...)
	list.items = append(list.items, partial...)
	return list
}

func (s *suggestionList) exact() bool {
	return len(s.items) > 0 && suggestionKey(s.items[s.selected].token) == suggestionKey(s.prefix) && s.end-s.start == utf8.RuneCountInString(s.prefix)
}

func (s *suggestionList) hint() string {
	if len(s.items) == 0 {
		return "Continue digitando ou pressione Esc para fechar"
	}
	if s.exact() {
		return "↑↓ Selecionar · Tab Completar · Enter Enviar · Esc Fechar"
	}
	return "↑↓ Selecionar · Tab ou Enter Completar · Esc Fechar"
}

func (a *App) handleSuggestionKey(key string) bool {
	list := a.suggestions
	n := len(list.items)
	switch key {
	case "esc":
		a.suggestions = nil
		a.refreshPreview()
	case "up", "down":
		if n > 0 {
			delta := 1
			if key == "up" {
				delta = -1
			}
			list.selected = (list.selected + delta + n) % n
		}
	case "tab", "enter":
		if n == 0 {
			return true
		}
		token := list.items[list.selected].token
		// Enter still submits an already complete prompt.
		if key == "enter" && list.exact() {
			return false
		}
		text := []rune(a.input.Value())
		before, after := string(text[:list.start]), string(text[list.end:])
		if after == "" {
			after = " "
		}
		value := before + token + after
		if a.input.CharLimit > 0 && utf8.RuneCountInString(value) > a.input.CharLimit {
			a.statusMsg = "O texto completo excede o limite do prompt."
			a.statusIsErr = true
			return true
		}
		a.input.SetValue(value)
		a.input.SetCursor(list.start + utf8.RuneCountInString(token) + 1)
		a.suggestions = nil
		a.refreshPreview()
	default:
		return false
	}
	return true
}

func (s *suggestionList) render(width, height int) (string, []string) {
	title, empty := "Projetos", "Nenhum projeto encontrado."
	if s.prefix[0] == '/' {
		title, empty = "Comandos do BitRail", "Nenhum comando do BitRail encontrado."
	}
	if len(s.items) == 0 {
		return title, []string{styleDim.Render(truncate(empty, width))}
	}
	title = fmt.Sprintf("%s · %d/%d", title, s.selected+1, len(s.items))
	start := max(0, s.selected-height+1)
	end := min(start+height, len(s.items))
	rows := make([]string, 0, end-start)
	column := min(22, width/3)
	for i := start; i < end; i++ {
		item := s.items[i]
		gap := strings.Repeat(" ", max(2, column-ansi.StringWidth(item.token)))
		line := truncate(item.token+gap+item.detail, width-2)
		if i == s.selected {
			rows = append(rows, styleSel.Width(width).Render("▸ "+line))
		} else {
			rows = append(rows, "  "+line)
		}
	}
	return title, rows
}
