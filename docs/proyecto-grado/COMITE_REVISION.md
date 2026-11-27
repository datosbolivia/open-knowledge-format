# Registro de Revisión Editorial y Vinculación Normativa

- **Ubicación Canónica:** `/home/andreschirinos/Proyectos/open-knowledge-format/docs/proyecto-grado/`
- **Estándar Referenciado:** `OKF / ODKF v0.4.1` (`SPEC.md`, `ns/v0.4.jsonld`, `schemas/`, `docs/rfcs/`, `docs/problemas/`, `docs/architecture/`, `connectors/`).

## Decisiones Editoriales Aplicadas

1. **Migración a repositorio normativo (`open-knowledge-format`):** traslada íntegramente el proyecto Quarto al repositorio donde reside la especificación `SPEC.md` y sus documentos fundacionales.
2. **Accesibilidad para lectores no totalmente técnicos:** Resumen Ejecutivo y Capítulos I, II, IV y V reescritos con lenguaje claro, analogías cotidianas y mínimo tecnicismo innecesario, además de un glosario explicativo en español llano (`Anexo L`).
3. **Capítulo III como núcleo técnico más extenso y narrativa causal:** amplía `chapters/03-marco-practico.qmd` con la génesis inductiva desde las diez problemáticas (`v0.1` $\rightarrow$ `v0.2` $\rightarrow$ `v0.3` $\rightarrow$ `v0.4.1`), rechazo justificado de alternativas ingenuas, modelo OSI L1–L7 ortogonal a `RFC-0002` (`L0`–`L3`), código e invariantes de auditoría verificados.
4. **Doce Anexos (`A`–`L`) anclados a especificaciones reales:** enlazan exhaustivamente `SPEC.md`, `RFC-0001`, `RFC-0002`, `pki_profiles.yaml`, `docs/problemas/01..10`, `operational-state-store.md`, `connectors/`, `37` casos de uso, `34` ADRs, pruebas, manual Colab/SemVer, memorias IFPUG/COCOMO II/VAN-TIR-RBC y glosario.
5. **Control estricto de calidad tipográfica Quarto + `apaquarto`:** eliminación de prefijos duplicados en referencias cruzadas (`La @tbl-x`, `el @apx-x`, `la @sec-x`) y verificación completa en HTML, DOCX y PDF sin advertencias.
