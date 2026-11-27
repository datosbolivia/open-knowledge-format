# Proyecto de Grado — Estándar OKF/ODKF v0.4.1 (UDABOL)

Documento académico completo del Proyecto de Grado **"Diseño e Implementación del Formato de Conocimiento Abierto Federado Orientado a Datos"**, alojado en el repositorio normativo matriz [`open-knowledge-format`](https://github.com/open-knowledge-format/open-knowledge-format) y construido con [Quarto](https://quarto.org/) + [`wjschne/apaquarto`](https://github.com/wjschne/apaquarto) (`documentmode: thesis`, formato APA 7 español).

## Criterio Editorial y Estructura

- **Capítulos I, II, IV y V + Resumen Ejecutivo:** redactados en lenguaje accesible para evaluadores interdisciplinarios (juristas, economistas, administradores y académicos).
- **Capítulo III (`chapters/03-marco-practico.qmd`):** capítulo central y más extenso, donde se explica con rigor técnico **cómo se llegó al tema** a partir de las 10 problemáticas reales documentadas en `docs/problemas/01..10`, las compensaciones arquitectónicas, la correspondencia OSI L1–L7 vs. `RFC-0002` L0–L3, la implementación (~58.2 KLOC) y la verificación empírica.
- **12 Anexos (`appendices/A..L`):** vinculados directamente a `SPEC.md`, `RFC-0001/0002`, `docs/problemas/`, `docs/architecture/operational-state-store.md`, `connectors/`, `schemas/`, `ns/`, `bundles/` y `datamesh-sdk`.

## Compilación

```bash
cd docs/proyecto-grado
quarto render tesis.qmd --to apaquarto-html
quarto render tesis.qmd --to apaquarto-docx
quarto render tesis.qmd --to apaquarto-pdf
```
