# Pri-Fly — карта нормативных источников

Эта карта отвечает на один вопрос: **где сегодня менять правило**. Она не
повторяет требования и не заменяет их. «Source set» — один явно названный
комплект взаимосвязанных файлов; у capability не может быть второго,
независимо редактируемого описания с тем же смыслом.

## Текущая ownership-карта

Строка ниже называет **один текущий source set** и его конечный OpenSpec path.
Состояние «Частично перенесено» означает: в OpenSpec уже есть baseline, но
указанные legacy-файлы всё ещё содержат правила, которых там нет. До смены
строки на «Перенесено» менять нужно весь названный current source set, а не
создавать второй пересказ.

| Capability | Единственный текущий source set | Состояние миграции | Конечный OpenSpec путь |
|---|---|---|---|
| Управление спецификацией и общая терминология | `openspec/specs/specification-governance/spec.md`, `openspec/specs/specification-governance/terms.md`, `openspec/specs/specification-governance/agent-brief.md` | Перенесено | `specification-governance` |
| Release documentation layout | `openspec/specs/release-documentation-layout/spec.md` | Перенесено | `release-documentation-layout` |
| Public release distribution | `openspec/specs/release-distribution/spec.md` | Перенесено | `release-distribution` |
| Модель продукта | `openspec/specs/product-model/spec.md` | Перенесено | `product-model` |
| Исполнение и вход задачи | `openspec/specs/domain-execution/spec.md` | Перенесено | `domain-execution` |
| Сценарии, пакеты, контекст и YAML authoring | `openspec/specs/workflow-and-context/spec.md` | Перенесено | `workflow-and-context` |
| Каталог и жизненный цикл решений Run | `openspec/specs/run-decisions/spec.md` | Перенесено | `run-decisions` |
| Runtime, ресурсы и хранение | `openspec/specs/runtime-resources/spec.md` | Перенесено | `runtime-resources` |
| Управление, безопасность и интерфейс | `openspec/specs/control-security-ux/spec.md` | Перенесено | `control-security-ux` |
| Локальная очередь задач проекта | `openspec/specs/project-task-queue/spec.md` | Перенесено; реализация и приёмка v0.13.77 в archived `2026-10-16-add-project-task-queue` | `project-task-queue` |
| Оркестрация эпиков | `openspec/specs/epic-orchestration/spec.md` | Перенесено. Приёмка Core `v0.13.96` сохранена в `2026-11-28-add-epic-orchestration`. Живая приёмка рабочих Workflow ведётся отдельно | `epic-orchestration` |
| Pri-Fly Light | active `openspec/changes/add-prifly-light-task-board/specs/prifly-light/spec.md`, `design.md`, `read-contract.md` | E6: реализация; released/production gates отдельно; после archive+sync источник `openspec/specs/prifly-light/spec.md` | `prifly-light` |
| Локальный монитор Run | `openspec/specs/local-run-monitor/spec.md` | Новая capability; source set установлен в `add-local-run-monitor` | `local-run-monitor` |
| Канонический AI Factory workflow | `openspec/specs/aif-classic-workflow/spec.md` | Новая capability; source set установлен в `harden-aif-classic-gate-routing` | `aif-classic-workflow` |
| CLI и публичный протокол | `openspec/specs/cli-protocol/spec.md` | Перенесено | `cli-protocol` |
| Качество и приёмка | `openspec/specs/quality-and-acceptance/` | Перенесено | `quality-and-acceptance` |
| Архитектурные решения | `openspec/specs/architecture-decisions/` | Перенесено | `architecture-decisions` |
| Foundation profile | `openspec/specs/foundation-profile/` | Перенесено | `foundation-profile` |
| Наблюдаемость, публикации и реакции | `openspec/specs/observability-publication-reactions/` | Перенесено | `observability-publication-reactions` |
| Delivery, статус и будущая очередь | `openspec/specs/delivery-roadmap/spec.md` | Перенесено | `delivery-roadmap` |
| Опубликованные контракты | `openspec/specs/published-contracts/spec.md` | Перенесено | `published-contracts` |

Historical documentation, evidence, manifests и custom document tooling были
удалены из release tree после полного cutover. Их exact history сохранена в
Git и archived OpenSpec changes; они не являются current source set и не
восстанавливаются как самостоятельные документы. Versioned JSON Schema и Go
definitions остаются product artifacts рядом с кодом, а не Markdown-копиями в
OpenSpec.

Explicit schema migration включена в main source sets `workflow-and-context`,
`control-security-ux`, `cli-protocol`, `published-contracts` и
`specification-governance`; ownership не меняется. Machine shapes находятся
рядом с Go types и в опубликованных schema bundles. История и baseline сохранены
в archived `2026-11-09-migrate-revoked-shared-schemas`.
Generic released-binary acceptance выполнена на Core `v0.13.89`;
evidence — `changes/archive/2026-11-09-migrate-revoked-shared-schemas/evidence/released-v0.13.89/README.md`.
Private authority acceptance не выполнялась и сохраняет отдельный статус.

## Как вести изменение

Пока `change-active-epic-parallelism` активен, его deltas уточняют текущий лимит
допуска в `epic-orchestration`, `cli-protocol` и `published-contracts`.
Владение спецификациями сохраняется. Запись `epic-state/2` хранит лимит отдельно от плана.

Активный change `name-runs-and-epic-coordinators` добавляет правила имени Run
в `local-run-monitor`, `runtime-resources`, `epic-orchestration` и
`cli-protocol`. Владение источниками сохраняется.

Активный change `name-epic-runs-and-chats` добавляет имена чатов Codex,
показ и переименование эпика в Full, а также чтение имени чата перед запуском.
Владение `epic-orchestration`, `local-run-monitor`, `cli-protocol` и `published-contracts` сохраняется.

Активный change `bind-successful-continuation-to-epic-task` добавляет правила привязки в `epic-orchestration`, `cli-protocol` и `published-contracts`. Владение этими источниками сохраняется.

Активный change `select-epic-codex-approval-reviewer` добавляет выбор
проверяющего для чатов задач штатного хоста Codex. Владение
`epic-orchestration` сохраняется.

Активный change `track-epic-task-continuation` уточняет привязку живого продолжения
и наблюдение в `epic-orchestration` и `cli-protocol`. Владение источниками сохраняется.

До archive `add-workflow-component-imports-and-layers` его deltas задают opt-in
folder `/2`, extension `/3` и compile-time composition. Остальные правила
workflow-and-context, CLI и published contracts сохраняют указанный выше source set.
Core implementation, release replay, выпуск пакета и пилот smsplace имеют отдельную приёмку.

1. Найди capability в таблице и прочитай её current source set.
2. Создай change: `openspec new change <kebab-case-name>`; для Codex можно
   попросить `$openspec-propose`.
3. В proposal назови затронутые capabilities. Пока строка не отмечена как
   перенесённая, меняй указанный source set, а OpenSpec change используй как
   проверяемый plan/delta.
4. Отдельный migration change переносит одну capability: создаёт проверяемый
   legacy coverage crosswalk, сохраняет acceptance meaning, затем меняет эту
   строку и входные ссылки. Постоянный OpenSpec spec использует понятные
   headings, а старые внутренние IDs остаются только в archived crosswalk.
   Только после этого `openspec/specs/...` становится источником правды.

Для локальной работы требуется только development tool, не часть Pri-Fly
binary: `npm install -g @fission-ai/openspec@1.11.0`. После установки
`openspec status` показывает активные changes. Архивированный change сохраняет
историю планирования в `openspec/changes/archive/`.

Пока `reuse-unchanged-verification-results` активен, его delta задаёт выбор
затронутых проверок локально и в CI, правила reuse и релизные ворота на
точном SHA. Source sets сохраняются в `quality-and-acceptance` и
`release-distribution`.

Change `parallelize-release-qualification` уточняет требования к полному
результату групп `qualify` в source set `release-distribution`.

Authority storage budget и owner recovery включены в main source sets
`runtime-resources`, `cli-protocol`, `published-contracts` и
`specification-governance`; storage-only migration не меняет saved Run contracts.

Marked Project step/call extensions включены в main source sets
`workflow-and-context`, `cli-protocol` и `specification-governance`; source
ownership остаётся прежним. Приёмка Core 0.13.78 и отдельный W6 handoff сохранены
в archived `2026-10-17-add-project-extension-native-call`. Native Call и saved
Run contracts не получают новой версии только из-за authoring вставки.

## Границы

Датированные HTML в `specs/delivery-roadmap/reports/` — ненормативные
аналитические снимки. [Roadmap](specs/delivery-roadmap/spec.md#factory-development)
ссылается на них как на основания выбранных направлений. Они не создают второй
backlog, не меняют ownership и не требуют custom document builder в проекте.

OpenSpec не меняет Go runtime, user-facing YAML, sealed JSON package или
сохранённые Runs. Historical release evidence и manifests сохранены в Git и
archive changes; текущая документация не переписывает эту историю.


Project worktree naming включён в main source sets `workflow-and-context`,
`runtime-resources`, `cli-protocol`, `published-contracts` и
`specification-governance`; ownership остаётся прежним. История реализации
сохранена в archived `2026-10-17-configure-project-worktree-names`. Naming
остаётся metadata authority, без новой версии saved Run лишь ради имени.

Пока `fix-reviewed-cancelled-writer-recovery` активен, его deltas уточняют
reviewed recovery после отмены writer и owner resolution для `domain-execution`,
`runtime-resources`, `cli-protocol` и `published-contracts`. Ownership остаётся
в main source sets; existing schemas и historical evidence не меняются.

Пока `add-nested-project-extension-points` активен, его deltas уточняют opt-in
package-declared points и explicit consumer bindings для `workflow-and-context`,
`cli-protocol`, `published-contracts` и `specification-governance`. Ownership
остаётся в main source sets. Новые authoring `/4` и points `/1` не меняют saved Runs.


Единые composition и points включены в main source sets `workflow-and-context`,
`cli-protocol`, `published-contracts` и `specification-governance`: extension `/5`,
folder `/3`, b2 и новые Project DTO. Старые `/3` и `/4` сохраняют собственные
boundaries и baseline active changes до своего archive/sync. Ownership не
переносится. История и evidence Core v0.13.85 сохраняются в archived
`2026-11-01-unify-workflow-composition-and-extension-points`. Приёмка downstream
остаётся отдельной; historical evidence не переписывается.

Доставка эксплуатационного справочника и обязательные updates host runner включены в main source sets `release-documentation-layout` и `cli-protocol`.
История реализации сохранена в archived `2026-11-02-add-agent-operations-handbook`. Нормативное владение не переносится. Прямые CLI-команды сохраняют явное обновление; saved Runs и published schemas не меняются.

Входы именования проекта включены в main source sets `workflow-and-context`,
`cli-protocol`, `runtime-resources`, `published-contracts` и `specification-governance`.
История сохранена в archived `2026-11-03-add-project-owned-worktree-naming-inputs`.
Opt-in profile `/5`, naming namespace, summary/start `/8` и claim snapshot `/5`
сохраняют прежние version boundaries. Ownership не переносится.
Released-Core приёмка issue №19 выполнена на `v0.13.88`; evidence —
`changes/archive/2026-11-03-add-project-owned-worktree-naming-inputs/evidence/released-acceptance.md`.

Объявленные параметры сборки и project-owned values включены в main source sets
`workflow-and-context`, `cli-protocol`, `published-contracts` и `specification-governance`.
История сохранена в archived `2026-11-10-add-project-owned-compile-parameters`.
Sidecars `/1` используют compiled variants профилей `/3`–`/5`; ownership не переносится.
Приёмка исходников C1–C8 и последующая проверка опубликованного Core `v0.13.90`
разделены в `changes/archive/2026-11-10-add-project-owned-compile-parameters/evidence/`.
Точный release SHA, signed assets и Linux probe записаны в `evidence/released-v0.13.90/README.md` этого archive.
Consumer workflows #3 сохраняет отдельную приёмку; old bundles и saved Run contracts сохраняются.

Сохранённый owner выбор migration Decision для exact project launch/build включён
в main source sets `workflow-and-context`, `control-security-ux`, `cli-protocol`,
`published-contracts` и `specification-governance`. Ownership не меняется.
История сохранена в archived `2026-11-10-remember-launch-schema-migration`.
Choice `/1` и Project DTO `/10` сохраняют прежний Run Binding и terminal revoke.
Source verification не означает выпуск Core или private authority acceptance.

Активный change `retire-prestable-runs` задаёт границу поддержки через поколение хранения Run.
Его deltas уточняют runtime-resources, cli-protocol, published-contracts, local-run-monitor и prifly-light.
