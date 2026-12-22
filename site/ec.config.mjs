// Code examples use the same colours as the call output on the home page.
// They have a file of their own because the API's pages, made by
// starlight-openapi, show code with a component that reads only this file.
import { codeDark, codeLight } from './src/code-theme.mjs';

export default {
  themes: [codeDark, codeLight],
  styleOverrides: { borderColor: ({ theme }) => theme.colors['editorGroup.border'] },
};
