const path = require('path');

// The colors are computed here: no dependency for a few shades
// (the "color" package was among the npm packages compromised in 2025)
const rgb = hex => [1, 3, 5].map(i => parseInt(hex.slice(i, i + 2), 16));
const toHSL = ([r, g, b]) => {
  r /= 255; g /= 255; b /= 255;
  const max = Math.max(r, g, b), min = Math.min(r, g, b);
  const l = (max + min) / 2;
  if (max === min) return [0, 0, l];
  const d = max - min;
  const s = l > .5 ? d / (2 - max - min) : d / (max + min);
  const h = max === r ? (g - b) / d + (g < b ? 6 : 0) : max === g ? (b - r) / d + 2 : (r - g) / d + 4;
  return [h * 60, s, l];
};
const fromHSL = ([h, s, l]) => {
  const k = n => (n + h / 30) % 12;
  const a = s * Math.min(l, 1 - l);
  const f = n => l - a * Math.max(-1, Math.min(k(n) - 3, Math.min(9 - k(n), 1)));
  return [f(0), f(8), f(4)].map(v => Math.round(v * 255));
};
const alpha = (hex, a) => `rgba(${rgb(hex).join(', ')}, ${a})`;
// Like Color(hex).lighten(ratio) / .darken(ratio): the lightness changes by ratio of itself
const lightness = (hex, ratio) => {
  const [h, s, l] = toHSL(rgb(hex));
  return `rgb(${fromHSL([h, s, Math.min(1, Math.max(0, l + l * ratio))]).join(', ')})`;
};

module.exports = {
  content: [
    path.resolve(__dirname, "./manager/src/**/*.tsx"),
    path.resolve(__dirname, "./common/**/*.tsx"),
    path.resolve(__dirname, "./manager.html"),
  ],
  darkMode: 'media', // or 'media' or 'class'
  theme: {
    extend: {
      minWidth: theme => ({
        ...theme('width'),
      }),
      minHeight: theme => ({
        ...theme('height'),
      }),
      "colors": theme => ({
        'black-alpha10': alpha('#000', .1),
        'white-alpha10': alpha('#FFF', .1),
        "nord-1": "#242932",
        "nord-2": "#20242c",
        "nord-3": "#1a1d23",
        "nord-4": "#16181d",
        "nord-5": "#0b0c0f",
        "nord0-alpha10": alpha("#2E3440", .1),
        "nord0-alpha20": alpha("#2E3440", .2),
        "nord0-alpha30": alpha("#2E3440", .3),
        "nord0-alpha40": alpha("#2E3440", .4),
        "nord0-alpha50": alpha("#2E3440", .5),
        "nord0-lighter": lightness("#2E3440", .5),
        "nord4-alpha10": alpha("#D8DEE9", .1),
        "nord4-alpha20": alpha("#D8DEE9", .2),
        "nord4-alpha30": alpha("#D8DEE9", .3),
        "nord4-alpha40": alpha("#D8DEE9", .4),
        "nord4-alpha50": alpha("#D8DEE9", .5),
        "nord4-alpha": alpha("#D8DEE9", .5),
        "nord4-darker": lightness("#D8DEE9", -.3),
        "nord6-alpha10": alpha("#ECEFF4", .1),
        "nord6-alpha20": alpha("#ECEFF4", .2),
        "nord6-alpha30": alpha("#ECEFF4", .3),
        "nord6-alpha40": alpha("#ECEFF4", .4),
        "nord6-alpha50": alpha("#ECEFF4", .5),
        "nord6-alpha": alpha("#ECEFF4", .5),
        "nord14-alpha50": alpha("#A3BE8C", .5),
        "nord14-alpha": alpha("#A3BE8C", .5),
        "nord14-darker": lightness("#A3BE8C", -.3),
        "nord11-alpha50": alpha("#BF616A", .5),
        "nord11-alpha": alpha("#BF616A", .5),
      }),
      maxWidth: theme => ({
        "1200": "1200px",
        "1500": "1500px"
      })
    },
    fontFamily: {
      'quicksand': ['Quicksand', 'sans-serif'],
      'mono': ['Courier New']
    }
  },
  plugins: [
    require('tailwind-nord'),
  ],
}
