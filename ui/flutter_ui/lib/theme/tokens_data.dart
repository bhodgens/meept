/// Frozen color tokens copied verbatim from `theme/tokens.json5` (W0).
///
/// Single source of truth for both the TUI (go:embed) and this GUI. The
/// role set is frozen: every variant must define exactly these 19 keys
/// (18 unified-theming roles + `backgroundTint`, plan 20261219-theme-variants
/// leaf 01). Guarded by the cross-surface parity test (L5).
const Map<String, Map<String, String>> kTokensData = {
  'cyberpunk': {
    'primary': '#FF6600',
    'primaryBright': '#FF8800',
    'primaryDark': '#CC5500',
    'primaryGlow': '#FFAA33',
    'accent': '#FF9933',
    'secondary': '#00FFAA',
    'success': '#00FFAA',
    'warning': '#FFCC00',
    // 2026-12-29 palette option 1: error #FF3366 -> #FF4F7B (same rose hue)
    // for 4.5:1 on surfaceAlt #2A2A2A (4.04 -> 4.55:1).
    'error': '#FF4F7B',
    'info': '#3399FF',
    'background': '#000000',
    'surface': '#1A1A1A',
    'surfaceAlt': '#2A2A2A',
    'border': '#333333',
    'textPrimary': '#E0E0E0',
    // 2026-12-26 (TX-1/AX-3 contrast wave): textMuted #6B7280 -> #8A93A3.
    // Old: 3.60:1 on surface (AA FAIL for body text). New: 5.62:1 on
    // surface, 4.64:1 on surfaceAlt — AA PASS. Mirrors tokens.json5
    // byte-for-byte; equals the meept house value (GUI-C6), so
    // house_variant_test.dart's two-role-diff pin still holds.
    'textMuted': '#8A93A3',
    'terminalGreen': '#33FF33',
    'terminalAmber': '#FFB000',
    'backgroundTint': '#33200A',
  },
  // meept — the house palette: palette C (plan 20261231-rail-shell-theme-parity,
  // master C1) — cyberpunk's accent ramp plus amber `info` (cyberpunk's
  // primaryGlow) on the deep charcoal neutral ladder pinned in the 05 TUI
  // rail-split sketch: surface #0E0E10, surfaceAlt #16161A, border #2C2C31,
  // textPrimary #E0E0E0, textMuted #8A8F98, error #FF3366. Mirrors tokens.json5.
  // 2026-12-31 contract delta (plan 20261231-rail-shell-theme-parity): the
  // 2026-12-30 mockup-grey neutrals (surface #1A1A1A, surfaceAlt #2A2A2A,
  // border #333333, textMuted #8A93A3) are replaced by the C1 table.
  'meept': {
    'primary': '#FF6600',
    'primaryBright': '#FF8800',
    'primaryDark': '#CC5500',
    'primaryGlow': '#FFAA33',
    'accent': '#FF9933',
    'secondary': '#00FFAA',
    'success': '#00FFAA',
    'warning': '#FFCC00',
    'error': '#FF3366',
    'info': '#FFAA33',
    'background': '#000000',
    'surface': '#0E0E10',
    'surfaceAlt': '#16161A',
    'border': '#2C2C31',
    'textPrimary': '#E0E0E0',
    'textMuted': '#8A8F98',
    'terminalGreen': '#33FF33',
    'terminalAmber': '#FFB000',
    'backgroundTint': '#33200A',
  },
  // meept-clean — byte-identical colour duplicate of `meept`, shipped without
  // the bundled gui-bg.png background picture. Only `meept` owns that
  // built-in background asset; backgrounds added by the user are stored per
  // palette under ~/.meept/backgrounds/<palette>/.
  // 2026-12-31 contract delta (plan 20261231-rail-shell-theme-parity): the
  // twin matches `meept` palette C (surface #0E0E10, surfaceAlt #16161A,
  // border #2C2C31, textPrimary #E0E0E0, textMuted #8A8F98, error #FF3366).
  'meept-clean': {
    'primary': '#FF6600',
    'primaryBright': '#FF8800',
    'primaryDark': '#CC5500',
    'primaryGlow': '#FFAA33',
    'accent': '#FF9933',
    'secondary': '#00FFAA',
    'success': '#00FFAA',
    'warning': '#FFCC00',
    'error': '#FF3366',
    'info': '#FFAA33',
    'background': '#000000',
    'surface': '#0E0E10',
    'surfaceAlt': '#16161A',
    'border': '#2C2C31',
    'textPrimary': '#E0E0E0',
    'textMuted': '#8A8F98',
    'terminalGreen': '#33FF33',
    'terminalAmber': '#FFB000',
    'backgroundTint': '#33200A',
  },
  // meept-lite — palette B (plan 20261231-rail-shell-theme-parity, master C2):
  // the low-noise companion to the house palette, used by the meept-lite
  // client colours. Cooler neutrals, softer status hues (mint secondary,
  // muted rose error, sky-blue info); sits directly after `meept-clean` in
  // file order.
  'meept-lite': {
    'primary': '#FF6600',
    'primaryBright': '#FF8800',
    'primaryDark': '#CC5500',
    'primaryGlow': '#FFAA33',
    'accent': '#FF9933',
    'secondary': '#00D9A0',
    'success': '#00D9A0',
    'warning': '#FFC44D',
    'error': '#FF4D72',
    'info': '#59A6FF',
    'background': '#0B0B0C',
    'surface': '#141519',
    'surfaceAlt': '#1D1F25',
    'border': '#2F333D',
    'textPrimary': '#E8E9EC',
    'textMuted': '#9AA1AE',
    'terminalGreen': '#00D9A0',
    'terminalAmber': '#FFC44D',
    'backgroundTint': '#101113',
  },
  'midnight': {
    'primary': '#7DC4FF',
    'primaryBright': '#A5D8FF',
    'primaryDark': '#4B79A8',
    'primaryGlow': '#9ECE6A',
    'accent': '#C0CAF5',
    'secondary': '#9ECE6A',
    'success': '#9ECE6A',
    'warning': '#E0AF68',
    'error': '#F7768E',
    'info': '#7AA2F7',
    'background': '#1A1B26',
    'surface': '#24283B',
    'surfaceAlt': '#2F334D',
    'border': '#414868',
    'textPrimary': '#C0CAF5',
    // Owner ruling (d) 2026-12-19: nudged #565F89 -> #767FA8 for the 3.0:1
    // muted-text floor vs #1A1B26 (2.76:1 -> 4.37:1, same blue-gray family).
    // 2026-12-29 palette option 1: #767FA8 -> #979CB2 (same hue) for 4.5:1
    // on all beds (surfaceAlt 3.16 -> 4.53:1).
    'textMuted': '#979CB2',
    'terminalGreen': '#73DACA',
    'terminalAmber': '#E0AF68',
    'backgroundTint': '#292E42',
  },
  // 2026-12-29 palette option 1: primary/secondary/warning/error/info/
  // textPrimary/textMuted lifted (hue-preserving) to clear AA on all beds.
  'solarized': {
    'primary': '#D3A001',
    'primaryBright': '#CB4B16',
    'primaryDark': '#839496',
    'primaryGlow': '#DC322F',
    'accent': '#2AA198',
    'secondary': '#9CB302',
    'success': '#9CB302',
    'warning': '#D3A001',
    'error': '#FF8482',
    'info': '#268ED7',
    'background': '#002B36',
    'surface': '#073642',
    'surfaceAlt': '#0E4449',
    'border': '#586E75',
    'textPrimary': '#9BABAB',
    'textMuted': '#8FADB7',
    'terminalGreen': '#859900',
    'terminalAmber': '#B58900',
    'backgroundTint': '#0A4250',
  },
  // nord — official Nord palette (nordtheme.com), polar-night foundation.
  // 2026-12-29 palette option 1: primary/secondary/error/textMuted lifted
  // (hue-preserving) to clear AA on all beds (worst bed surfaceAlt).
  'nord': {
    'primary': '#8BC5D5',
    'primaryBright': '#8FBCBB',
    'primaryDark': '#5E81AC',
    'primaryGlow': '#81A1C1',
    'accent': '#B48EAD',
    'secondary': '#A6C68B',
    'success': '#A6C68B',
    'warning': '#EBCB8B',
    'error': '#F3A8AF',
    'info': '#81A1C1',
    'background': '#2E3440',
    'surface': '#3B4252',
    'surfaceAlt': '#434C5E',
    'border': '#4C566A',
    'textPrimary': '#ECEFF4',
    'textMuted': '#B3BDC9',
    'terminalGreen': '#A3BE8C',
    'terminalAmber': '#EBCB8B',
    'backgroundTint': '#3E4F63',
  },
  // gruvbox — official gruvbox dark palette (morhetz/gruvbox).
  // 2026-12-29 palette option 1: primary/secondary/error/textMuted lifted
  // (hue-preserving) to clear AA on all beds (worst bed surfaceAlt).
  'gruvbox': {
    'primary': '#FFA55C',
    'primaryBright': '#FABD2F',
    'primaryDark': '#AF600A',
    'primaryGlow': '#FEAE54',
    'accent': '#D3869B',
    'secondary': '#92C87E',
    'success': '#B8BB26',
    'warning': '#FABD2F',
    'error': '#FFA196',
    'info': '#83A598',
    'background': '#282828',
    'surface': '#3C3836',
    'surfaceAlt': '#504945',
    'border': '#665C54',
    'textPrimary': '#EBDBB2',
    'textMuted': '#C9B89C',
    'terminalGreen': '#B8BB26',
    'terminalAmber': '#FABD2F',
    'backgroundTint': '#4A3F33',
  },
  // dracula — official Dracula palette (draculatheme.com).
  // 2026-12-29 palette option 1: primary/error lifted (hue-preserving) to
  // clear AA on all beds (worst bed surfaceAlt).
  'dracula': {
    'primary': '#CAA6FF',
    'primaryBright': '#D6ACFF',
    'primaryDark': '#9A75D6',
    'primaryGlow': '#E3CDFF',
    'accent': '#FF79C6',
    'secondary': '#8BE9FD',
    'success': '#50FA7B',
    'warning': '#F1FA8C',
    'error': '#FF9C9C',
    'info': '#8BE9FD',
    'background': '#282A36',
    'surface': '#343746',
    'surfaceAlt': '#44475A',
    'border': '#6272A4',
    'textPrimary': '#F8F8F2',
    'textMuted': '#A9B5DE',
    'terminalGreen': '#50FA7B',
    'terminalAmber': '#FFB86C',
    'backgroundTint': '#3E405C',
  },
  // acid — in-house neon-family scheme (cyberpunk sibling): lime on charcoal.
  'acid': {
    'primary': '#B6FF3C',
    'primaryBright': '#D2FF7A',
    'primaryDark': '#7ACC1F',
    'primaryGlow': '#E0FF9E',
    'accent': '#3CFFD2',
    'secondary': '#3CFFD2',
    'success': '#66FF66',
    'warning': '#F5E663',
    'error': '#FF4D6D',
    'info': '#4DD2FF',
    'background': '#0A0F0A',
    'surface': '#141B14',
    'surfaceAlt': '#1E281E',
    'border': '#2E3D2E',
    'textPrimary': '#DDF5DD',
    // 2026-12-29 palette option 1: #77907A -> #79937C for 4.5:1 on surfaceAlt.
    'textMuted': '#79937C',
    'terminalGreen': '#66FF66',
    'terminalAmber': '#F5E663',
    'backgroundTint': '#14290F',
  },
  // ember — in-house neon-family scheme (cyberpunk drifted hotter): warm
  // red-amber on near-black brown.
  'ember': {
    'primary': '#FF5C33',
    'primaryBright': '#FF8A66',
    'primaryDark': '#CC3A1F',
    'primaryGlow': '#FFB199',
    'accent': '#FFAA33',
    'secondary': '#FFC300',
    'success': '#B8E986',
    'warning': '#FFC300',
    // 2026-12-29 palette option 1: error #FF2D55 -> #FF3D62 for 4.5:1 on surfaceAlt.
    'error': '#FF3D62',
    'info': '#58A6FF',
    'background': '#120D0B',
    'surface': '#1F1712',
    'surfaceAlt': '#2B211A',
    'border': '#43342A',
    'textPrimary': '#F2E8E1',
    'textMuted': '#9A8878',
    'terminalGreen': '#B8E986',
    'terminalAmber': '#FFC300',
    'backgroundTint': '#33150A',
  },
  // sociopath — LIGHT theme (master ruling (c)): near-white paper, ink text,
  // saturated accents dark enough for AA on white. textPrimary is DARK.
  'sociopath': {
    'primary': '#B42318',
    'primaryBright': '#D92D20',
    'primaryDark': '#7A271A',
    'primaryGlow': '#F97066',
    'accent': '#93370D',
    'secondary': '#067647',
    'success': '#067647',
    // 2026-12-29 palette option 1: warning #B54708 -> #B24608 and error
    // #D92D20 -> #C9261A (darkened) for 4.5:1 on surfaceAlt #E9E8E4.
    'warning': '#B24608',
    'error': '#C9261A',
    'info': '#175CD3',
    'background': '#FAFAF8',
    'surface': '#F2F1EE',
    'surfaceAlt': '#E9E8E4',
    'border': '#C9C7C0',
    'textPrimary': '#161616',
    'textMuted': '#686864',
    'terminalGreen': '#067647',
    'terminalAmber': '#B54708',
    'backgroundTint': '#F3E9DC',
  },
};
