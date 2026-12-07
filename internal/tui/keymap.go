package tui

import "bitrail/internal/tui/panes"

// KeyHint pairs a shortcut label with a short description for the footer and help overlay.
type KeyHint struct {
	Key  string
	Desc string
}

// GlobalKeyHints returns the primary footer shortcuts (Atelier Noir).
func GlobalKeyHints() []KeyHint {
	return []KeyHint{
		{Key: "n", Desc: "Nova"},
		{Key: "^K", Desc: "Comandos"},
		{Key: "r", Desc: "Retomar"},
		{Key: "1-4", Desc: "Painéis"},
		{Key: "[ ]", Desc: "Abas"},
		{Key: "b", Desc: "Zoom"},
		{Key: "?", Desc: "Ajuda"},
		{Key: "Ctrl+C", Desc: "Sair"},
	}
}

// ProjectKeyHints returns contextual footer shortcuts when [2] Projetos (@) is focused.
func ProjectKeyHints() []KeyHint {
	return []KeyHint{
		{Key: "a", Desc: "Novo Projeto"},
		{Key: "e", Desc: "Editar"},
		{Key: "d", Desc: "Excluir"},
		{Key: "Enter", Desc: "Nova Demanda"},
		{Key: "^K", Desc: "Comandos"},
		{Key: "1-4", Desc: "Painéis"},
		{Key: "?", Desc: "Ajuda"},
		{Key: "Ctrl+C", Desc: "Sair"},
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
	body := theme.PaneTitleFocus.Render("◆ BitRail — Atalhos de Teclado") + "\n\n" +
		"Navegação Global:\n" +
		"  Ctrl+K         Abrir Command Palette (busca rápida de ações)\n" +
		"  1 / 2 / 3      Focar [1] Demandas, [2] Projetos (@), [3] Agentes\n" +
		"  4 ou Tab       Focar Painel Direito (Detalhes)\n" +
		"  b              Expandir/recolher painel lateral (modo foco)\n" +
		"  [ / ]          Alternar abas (Resumo, Perguntas, Spec, Logs -p, Diff & PR)\n" +
		"  Mouse          Clique nas abas/itens e scroll do mouse para rolar\n" +
		"  j / k ou ↑ / ↓ Mover cursor ou rolar conteúdo\n" +
		"  h / l ou ← / → Rolar horizontalmente no painel direito (ex.: tabelas/código)\n" +
		"  n              Abrir modal Nova Demanda (com autocomplete @projeto)\n" +
		"  r              Retomar demanda com erro/interrompida (modal: instruções opcionais ao Executor)\n" +
		"  f              Ajuste pós-entrega de run DONE (modal: relato do teste → follow-up na mesma branch/PR)\n" +
		"  c              Na aba Diff & PR: copiar comando de reprodução / saída ou abrir arquivo no $EDITOR\n" +
		"  Enter          No painel [3], define o agente ativo em config.yaml\n" +
		"  R              Recarregar demandas, projetos e configuração do disco\n\n" +
		"Projetos (@) — Painel [2]:\n" +
		"  a              Adicionar projeto (nome/ID + diretório com autocomplete Tab)\n" +
		"  e              Editar projeto selecionado\n" +
		"  d              Excluir projeto selecionado de projects.yaml\n" +
		"  Enter          Abrir Nova Demanda preenchida com @projeto\n\n" +
		"Checkpoints Humanos da FSM:\n" +
		"  Perguntas      ↑/↓ (opção), Space (marcar / alternar premissa falsa), Enter (confirmar), ←/→/p (navegar), e (nota), Ctrl+S (enviar)\n" +
		"  Spec           a (aprovar), A (aprovar excedente legado), r (revisar com feedback), x (cancelar)\n" +
		"  Delivery       ↑/↓ (estratégia), Enter (executar Git/PR determinístico)\n\n" +
		"Segurança:\n" +
		"  Ctrl+C         cancela a run selecionada (kill -pgid); sem run selecionada ativa: 2x cancela todas e sai\n" +
		"  q              Encerra a TUI (ou fecha ajuda)\n\n" +
		theme.FormatKeyHint("Esc/?", "Fechar ajuda")

	return theme.RenderModal(w, body)
}
