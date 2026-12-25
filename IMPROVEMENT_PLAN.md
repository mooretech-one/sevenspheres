# SevenSpheres Improvement Plan

**Updated:** 2026-06-24  
**Vault:** `~/Desktop/Grok/Projects/SevenSpheres.md`

## Current state

Go web app — seven synchronized knowledge views at `http://localhost:14285/view`. MooreLife-adjacent content browser.

## Priorities

| P | Item | Success criteria |
|---|------|------------------|
| P0 | `./run.sh` smoke test | Server starts; `/view` renders all seven spheres |
| P1 | Data refresh from MooreLife | Sphere content syncs when new stories upload |
| P2 | Build reproducibility | `build.sh` / Makefile produce deployable binary |
| P3 | Mobile-friendly view | Basic responsive layout for tablet reading |

## Out of scope (this cycle)

- Full rewrite to Python/PySide6
- Public internet deployment (local-first)