// svgo, which Astro uses to shrink SVG files, gets newer css-select and
// css-what than it asks for, through "overrides" in package.json (docs-site
// decision 10). These are the packages svgo uses to find which elements a
// style rule applies to. This test checks that svgo still moves each rule of
// a style block onto the right elements, so an update that breaks them fails
// here and not in a picture on the site.
import assert from 'node:assert/strict';
import { test } from 'node:test';
// Astro's own copy of svgo, which npm puts at the top of node_modules while
// the site has only one copy.
import { optimize } from 'svgo';

const picture = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10">
  <style>
    .a { fill: red }
    g > rect:first-child { stroke: blue }
    [data-x="1"] { opacity: .5 }
    rect:not(.a) { fill: green }
    rect { stroke-width: 1 }
  </style>
  <g>
    <rect class="a" width="5" height="5"/>
    <rect data-x="1" width="2" height="2"/>
  </g>
</svg>`;

// The style of each element in the result, in the order they come.
function styles(svg) {
  return [...svg.matchAll(/style="([^"]*)"/g)].map((m) => m[1].split(';').sort());
}

test('svgo puts each style rule on the elements it selects', () => {
  // Colours and numbers are left as written, so only where the rules land is
  // checked, not how svgo shortens them.
  const { data } = optimize(picture, {
    plugins: [{ name: 'preset-default', params: { overrides: { convertColors: false, minifyStyles: false } } }],
  });
  assert.deepEqual(styles(data), [
    // The first rectangle: its class, and the first child of a group.
    ['fill:red', 'stroke:blue'],
    // The second: its data-x attribute, and having no class "a".
    ['fill:green', 'opacity:.5'],
  ]);
  // svgo moves a rule only when it selects one element. This one selects
  // both rectangles, so it stays in the style block and on neither of them.
  assert.match(data, /<style>[^<]*stroke-width:1/);
});
