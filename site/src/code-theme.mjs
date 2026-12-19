// Colours for every code example, so they match the call output on the home
// page (src/components/CallOutput.astro): keys and commands in teal, text
// values in green, comments grey, on a pale slate box in the light theme and
// a dark slate box in the dark theme.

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
      { scope: ['string', 'markup.inline.raw'], settings: { foreground: colours.green } },
      {
        scope: ['entity.name.tag', 'support.type.property-name', 'entity.name.function', 'support.function', 'keyword'],
        settings: { foreground: colours.accent },
      },
      { scope: ['constant', 'variable.other.constant'], settings: { foreground: colours.bold, fontStyle: 'bold' } },
      // Shell: the command in teal, its options grey, its other words plain.
      { scope: ['entity.name.command', 'support.function.builtin'], settings: { foreground: colours.accent } },
      { scope: ['string.unquoted.argument', 'meta.argument'], settings: { foreground: colours.text } },
      { scope: ['variable.parameter', 'constant.other.option'], settings: { foreground: colours.dim, fontStyle: '' } },
      { scope: ['punctuation'], settings: { foreground: colours.dim } },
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
    bold: '#f8fafc',
  },
});
