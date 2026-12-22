# Architecture

Two pictures of what is built today, drawn from the code and these docs. When a pull request adds, removes or renames a part of the proxy, an ingress, an exporter or something outside it talks to, it updates both pictures too.

- [hotline-proxy.svg](hotline-proxy.svg): the proxy at a glance, with [hotline-proxy.png](hotline-proxy.png) made from it for the main README. A hand-written SVG: the seven ingresses, the call path to the vendor past the address guard (the check that refuses loopback and private addresses), the checks and records beside the call, and where records go. The disk queue an otlp exporter keeps while its collector is down is drawn inside the exporters, as it is part of them, not an output.
- [data/](data/README.md): what the proxy produces: every message and field it sends, where each field comes from, and how data flows through the proxy, with `dataFlow`, `dataRecords` and `dataFields` views in the same C4 model.
- [packages.c4](packages.c4): the Go packages of the proxy and of the control plane, and who may import whom, in the same LikeC4 model. Each package sits inside its part of Hotline, carries one group tag (`#ledger`, `#spec-checks`, `#export`, `#network`, `#domain`, `#utilities`, `#entry`, `#storage`) and `#test-only` when only tests use it. This file is the rule: `make arch-rules` builds the `.go-arch-lint.yml` of each module from it. Views: `packages` (all, coloured by group) and one per group, such as `packages_ledger`, and `packages_control_plane`.
- [code.c4](code.c4): built by `make arch-rules` from `go list`, never by hand. When the code's imports differ from `packages.c4`, it holds a model diff named `code`: pick it in the panel at the top right of a view to see new imports in green and unused arrows in red. `make arch-rules` and CI fail until it is empty; change the code, or change `packages.c4` (with Peter's agreement), or accept the code's version with `npx likec4@1.61.1 diff apply code docs/architecture` (it writes the arrows into hotline.c4: move them to packages.c4).
- [hotline.c4](hotline.c4): the same parts as a C4 model in [LikeC4](https://likec4.dev) format. C4 is a way to draw software at a few zoom levels. Its views are `index` (the system and what it talks to), `containers` (the programs and stores inside Hotline) and `proxy` (the parts of `hotline-proxy run`).

To see the C4 views, from the root of the repo:

```
pkill -f likec4
npx likec4@1.61.1 start docs/architecture
```

Then open http://localhost:5173/view/index. Check the model after a change with `npx likec4@1.61.1 validate docs/architecture`. After changing packages.c4 or the proxy's imports, run `make arch-rules` and commit `.go-arch-lint.yml` and `code.c4`.
