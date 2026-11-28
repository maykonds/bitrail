package tui

import "koda/internal/tui/panes"

// KeyHint pairs a shortcut label with a short description for the footer and help overlay.
type KeyHint struct {
	Key  string
	Desc string
}

// GlobalKeyHints returns the primary footer shortcuts (lazygit/lazydocker style).
func GlobalKeyHints() []KeyHint {
	return []KeyHint{
		{Key: "n", Desc: "Nova Demanda"},
		{Key: "1/2/3/4", Desc: "Focar Painel"},
		{Key: "[/]", Desc: "Abas"},
		{Key: "j/k", Desc: "Navegar"},
		{Key: "R", Desc: "Recarregar"},
		{Key: "?", Desc: "Ajuda"},
		{Key: "Ctrl+C", Desc: "Cancelar/Sair"},
	}
}

// RenderHelpOverlay returns a concise keyboard reference modal.
func RenderHelpOverlay(theme panes.Theme, width int) string {
	w := width - 12
	if w > 76 {
		w = 76
	}
	if w < 44 {
		w = 44
	}
	body := theme.PaneTitleFocus.Render("KODA — Atalhos de Teclado") + "\n\n" +
		"Navegação Global:\n" +
		"  1 / 2 / 3      Focar [1] Demandas, [2] Projetos (@), [3] Agentes\n" +
		"  4 ou Tab       Focar Painel Direito (Detalhes)\n" +
		"  [ / ]          Alternar abas (Resumo, Perguntas, Spec, Logs -p, Diff & PR)\n" +
		"  j / k ou ↑ / ↓ Mover cursor ou rolar conteúdo\n" +
		"  n              Abrir modal Nova Demanda (com autocomplete @projeto)\n" +
		"  Enter          No painel [3], define o agente ativo em config.yaml\n" +
		"  R              Recarregar demandas, projetos e configuração do disco\n\n" +
		"Checkpoints Humanos da FSM:\n" +
		"  Perguntas      Tab/Shift+Tab (pergunta), ↑/↓ + Space (opção), e (nota), Ctrl+S (enviar)\n" +
		"  Spec           a (aprovar), r (revisar com feedback), x (cancelar)\n" +
		"  Delivery       ↑/↓ (estratégia), Enter (executar Git/PR determinístico)\n\n" +
		"Segurança:\n" +
		"  Ctrl+C         1x cancela run ativa (kill -pgid); 2x ou ocioso encerra a TUI\n" +
		"  q              Encerra a TUI (ou fecha ajuda)\n\n" +
		theme.FormatKeyHint("Esc/?", "Fechar ajuda")

	return theme.ModalBox.Width(w).Render(body)
}
