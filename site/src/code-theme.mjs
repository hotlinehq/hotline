// Colours for every code example, so they match the call output on the home
// page (src/components/CallOutput.astro), with the usual colours for each
// language: keys and commands teal, text values green, options, true, false
// and numbers orange, variables purple, comments grey. The box is pale slate
// in the light theme and dark slate in the dark theme.

function codeTheme({ name, type, colours }) {
  return {
    name,
    type,
    colors: {
      'editor.background': colours.bg,
      'editor.foreground': colours.text,
      'editorGroupHeader.tabsBackground': colours.bar,
      'tab.activeBackground': colours.bg,
      'tab.activeForeground': colours.text,
      'tab.inactiveBackground': colours.bar,
      'tab.activeBorderTop': colours.accent,
      'editorGroup.border': colours.line,
      'tab.border': colours.line,
      'titleBar.activeBackground': colours.bar,
      'titleBar.activeForeground': colours.text,
      'titleBar.border': colours.line,
      'terminal.background': colours.bg,
      'terminal.foreground': colours.text,
      'editor.selectionBackground': colours.line,
    },
    tokenColors: [
      { settings: { foreground: colours.text } },
      { scope: ['comment', 'punctuation.definition.comment'], settings: { foreground: colours.dim, fontStyle: 'italic' } },
      // YAML: keys teal, text values green, true, false and numbers orange.
      { scope: ['entity.name.tag'], settings: { foreground: colours.accent } },
      { scope: ['string'], settings: { foreground: colours.green } },
      { scope: ['constant.language', 'constant.numeric'], settings: { foreground: colours.orange } },
      { scope: ['punctuation.separator.key-value', 'punctuation.definition.block.sequence'], settings: { foreground: colours.dim } },
      // Shell: the command teal, its options orange, quoted text green,
      // variables and the joins between commands (&&, |) purple, the
      // other words (addresses, file names) plain.
      { scope: ['entity.name.command', 'support.function.builtin'], settings: { foreground: colours.accent, fontStyle: 'bold' } },
      { scope: ['constant.other.option'], settings: { foreground: colours.orange } },
      { scope: ['string.unquoted.argument'], settings: { foreground: colours.text } },
      { scope: ['variable', 'keyword.operator', 'punctuation.separator.statement'], settings: { foreground: colours.purple } },
    ],
  };
}

export const codeLight = codeTheme({
  name: 'hotline-light',
  type: 'light',
  colours: {
    bg: '#f8fafc',
    bar: '#f1f5f9',
    line: '#e2e8f0',
    text: '#1e293b',
    dim: '#64748b',
    accent: '#0e7490',
    green: '#15803d',
    orange: '#b45309',
    purple: '#7c3aed',
    bold: '#0f2a3a',
  },
});

export const codeDark = codeTheme({
  name: 'hotline-dark',
  type: 'dark',
  colours: {
    bg: '#0f1f2b',
    bar: '#13283a',
    line: '#1e3a4c',
    text: '#e2e8f0',
    dim: '#94a3b8',
    accent: '#22d3ee',
    green: '#4ade80',
    orange: '#fbbf24',
    purple: '#c4b5fd',
    bold: '#f8fafc',
  },
});
