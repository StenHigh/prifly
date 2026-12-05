# Published Contracts Specification

## Purpose

Определяет правила публикации, совместимости и проверки machine-readable
contracts Pri-Fly, не подменяя сами JSON Schema и Go types Markdown-копией.

## Requirements

### Requirement: Семантика и machine shape имеют разные, явные источники
Published-contracts capability SHALL отделять semantic rule от machine shape.
OpenSpec MUST быть current source для смысла publication, compatibility,
validation boundary и ownership. Versioned JSON Schema, generated public
bundles и corresponding Go types MUST оставаться exact product artifacts;
OpenSpec MUST NOT дублировать их поля или bytes.

#### Scenario: Автор меняет публичный contract
- **WHEN** изменение затрагивает observable JSON DTO или definition
- **THEN** author изменяет semantic capability и exact product artifact вместе,
  а crosswalk/verification показывает их declared relationship

### Requirement: Опубликованный contract сохраняет compatibility boundary
A published contract MUST иметь явную version/identity boundary. Изменение
MUST NOT silently расширять closed historical shape, менять meaning accepted
Run или считать новый Go field частью старого public contract. Новый behavior
MUST использовать declared compatible version/bundle либо быть rejected before
use.

Версия состояния, объявленная ради записываемого факта, MUST быть достижимой:
Run, который этот факт несёт, MUST запечатываться именно ею. Объявить версию,
опубликовать её бандл и перечислить её в capability document, но записывать
факт под прежней версией — то же silently расширение закрытой формы, только
совершённое с другой стороны: поле появляется в Run, чей контракт его не
описывает, и бандл этой версии собственный Run отвергает.

Проверка достижимости MUST читать запечатанный Run, а не объявление: наличие
строки в лестнице, бандла в каталоге и capability в документе не является
доказательством того, что этой версией что-либо запечатано.

#### Scenario: Новое поле нужно новому reader
- **WHEN** новая capability требует дополнительное public поле
- **THEN** historical reader and saved Run сохраняют прежний shape и meaning,
  а новый contract объявляет собственную versioned boundary

#### Scenario: Объявленная версия состояния ничем не запечатана
- **WHEN** версия состояния объявлена ради записываемого факта, но ни один Run
  ею не запечатывается
- **THEN** это дефект контракта, а не экономия: Run несёт поле под версией,
  чей опубликованный контракт его не описывает, и проверка обязана падать

#### Scenario: Run несёт факт, ради которого версия объявлена
- **WHEN** Run запечатывает перевод профилей модели либо его план объявляет
  профиль модели
- **THEN** Run запечатан версией, объявленной ради этого факта, и бандл этой
  версии принимает этот Run

### Requirement: Fixtures и schema checks не являются qualification evidence
Contract documentation SHALL различать structural schema validation, semantic
admission, runtime execution и release qualification. Positive fixture,
generated-schema match или successful document check MUST NOT обещать
installed adapter, permissions, external effect или qualified profile.

#### Scenario: Baseline fixture проходит shape validation
- **WHEN** fixture проходит declared schema check
- **THEN** result говорит только о форме и явно сохраняет отдельный execution
  status вместо заявления о runtime qualification

### Requirement: Contract publication проверяется против canonical artifacts
Published contract surface MUST иметь reproducible verification, которая
обнаруживает расхождение generated schema, embedded/runtime representation,
fixture registry и declared compatibility boundary. Documentation count or
inventory claim MUST быть проверен against canonical artifact before он
становится current fact.

#### Scenario: Inventory расходится с artifact
- **WHEN** документированное количество contracts отличается от actual
  machine-readable inventory
- **THEN** migration records the discrepancy, determines its source and fixes
  only the supported current claim with an explicit verification; it does not
  relabel historical evidence or silently normalize bytes

### Requirement: Legacy contract material остаётся историческим до final cleanup
Migration SHALL сохранять byte-identical legacy contract guide, fixtures,
schemas, Go definitions, evidence и manifests до общего final cleanup. Archive
crosswalk MUST record legacy inventory/status vocabulary and map it to the
permanent contract rules without exposing old record IDs as a new authoring API.

#### Scenario: Постоянная спецификация ссылается на legacy baseline
- **WHEN** reader needs provenance старого baseline contract
- **THEN** он находит exact historical record в archive or Git, а permanent
  spec остаётся readable current rule without a second editable baseline

### Requirement: Direct checkout state имеет отдельную compatible version boundary

Published machine contracts for direct checkout Workspace SHALL use a new
declared state/read compatibility boundary. Previous worktree-only schemas,
bundles and saved Runs MUST retain their original shape and meaning; a reader
without the new boundary MUST refuse new state rather than treating checkout as
a disposable worktree.

#### Scenario: Старый reader встречает новый Workspace mode
- **WHEN** binary without the declared compatible state reader opens a Run with
  direct checkout Workspace data
- **THEN** it refuses that authority state without changing or cleaning the
  repository

### Requirement: Queue binding имеет достижимую opt-in compatibility boundary

Queue документы SHALL иметь отдельные closed versioned schemas и authority происхождение. Run с QueueTaskBinding SHALL запечатываться новой границей `core-state/44` и читаться как `core-read/44`; прежние state/read bundles и Runs MUST оставаться byte/meaning compatible. Project queue review/result SHALL использовать `project-launch-summary/4` и `project-start/4` только при queue selection; запуск без неё SHALL сохранять прежние версии.

Новые canonical definitions, generated public bundles, readers, writers, capability declarations, glossary mappings и author index SHALL изменяться вместе. Structural tests SHALL читать реально запечатанный queue Run и его read output, а также проверять legacy отсутствие queue binding; исторические bundles и release evidence MUST NOT переписываться. Отдельная queue state/read форма SHALL явно различать task revision, claim generation, intent и Run association.

#### Scenario: Queue-bound Run реально запечатан
- **WHEN** reviewed queue-bound start допускает Run
- **THEN** сохранённый Run и read output принимаются новым declared bundle и содержат exact binding; прежняя closed версия не получает это поле

#### Scenario: Прежний start без очереди
- **WHEN** обычный project start или legacy reader работает без queue selection
- **THEN** версии/поля прежнего контракта сохраняются, queue не появляется автоматически

### Requirement: Durable storage budget имеет явную writer compatibility boundary
Persisted configurable storage ceiling SHALL поставляться в новой storage
version после baseline storage 9 с атомарной supported migration. Migration
MUST сохранять прежний effective default, authority identity, Run/event bytes,
pins, claims и receipts; read-only show/prepare MUST NOT мигрировать storage.
Устаревший writer, открытый до migration, MUST отказываться до записи после
изменения storage header; обновлённый writer SHALL читать current persisted
setting при каждом budget decision. Downgrade binary MUST NOT обещать
read/write совместимость с новой storage version.

Новые status/review/result и authority budget control SHALL иметь отдельные
closed versioned schemas и реально emitted fixtures. Existing Run state/read,
Problem и plain doctor contracts MUST NOT получать новые fields/meaning.
Historic schemas/bundles/evidence SHALL сохранять bytes. Storage-only migration
MUST NOT трактоваться как новая WorkflowRevision или пересчёт принятых Run.

#### Scenario: Старый process продолжает запись после migration
- **WHEN** старый writer держал соединение до перехода storage на новую version
- **THEN** его следующая write transaction отказывается как incompatible до mutation, без обхода нового ceiling

#### Scenario: Reader выполняет prepare на storage 9
- **WHEN** новый CLI читает budget или готовит повышение на прежней authority
- **THEN** storage header и история остаются прежними, review явно показывает требуемый upgrade, а setting не повышается автоматически

### Requirement: Project worktree naming имеет opt-in version boundary

Новые naming declaration, allocation metadata и review/result fields SHALL публиковаться как новые closed versioned authoring и CLI/authority формы. Профили `/2`, `/3`, старые launch summary/start/claim views и historical bundles MUST сохранять bytes и meaning. Явный переход shared profile на `/4` SHALL быть достаточен для включения naming declaration; init/start/runner upgrade MUST NOT автоматически менять существующий shared profile.

Новый reader SHALL поддерживать legacy hash claims без naming metadata. Старый reader MUST отвергать новый authority claim contract до любых ownership effects; отсутствие понимания named allocation MUST NOT превращаться в удаление/переименование дерева. Saved Run contracts, WorkflowRevision и StepDefinition MUST NOT получать новые версии только из-за внешнего имени рабочего дерева; при отсутствии нового Run field прежние state/read contracts SHALL сохраняться.

Новые review/result формы SHALL одновременно поддерживать naming и существующий queue-bound launch; queue identity, intent и idempotency semantics MUST сохраняться. Structural проверки SHALL валидировать фактические outputs и persisted claim bytes, проверять отказ старой closed schema для новых полей и отсутствие новых полей в legacy outputs.

Выбор wire version SHALL учитывать metadata передаваемого claim даже после удаления policy из shared profile: named handover MUST NOT расширять старую closed форму. Отсутствие настройки SHALL сохранять старые output versions для обычного hash пути без inherited naming metadata.

Текущий source set — `openspec/specs/published-contracts/spec.md` и canonical JSON/Go artifacts; ownership не переносится. Historical evidence и archived changes MUST оставаться неизменными.

#### Scenario: Named launch вместе с queue selection
- **WHEN** профиль `/4` создаёт named worktree для queue-bound launch
- **THEN** новые output schemas принимают реальные naming и queue данные, Run сохраняет штатную queue association и прежнюю границу state/read для queue

#### Scenario: Новый claim прочитан старым reader
- **WHEN** authority содержит новый allocation contract, который reader не поддерживает
- **THEN** reader возвращает unsupported contract до Git/filesystem/claim mutation

#### Scenario: Профиль не включает настройку
- **WHEN** `/2`, `/3` или `/4` без `worktree_naming` запускает прежний workflow без передачи named claim
- **THEN** naming fields отсутствуют, имена и ранее применимые output/state versions сохраняются

### Requirement: Unified authoring uses additive closed schemas
Новые authoring contracts SHALL публиковаться как `prifly-extension/5` и `prifly-project-workflow/3`. Existing sidecar `prifly-extension-points/1`, `/4` schema и исторические bundles MUST сохранять bytes и meaning.

Новые CLI DTO SHALL иметь отдельные closed версии: compile `/4`, launch summary `/7`, start `/7`, build provenance `/3` и composition `/2`. Additive bundle SHALL называться `workflow-composition-points.schema.json`. Unknown fields MUST отказываться в соответствующей version boundary.

Новая metadata SHALL храниться в provenance и Project DTO. Она MUST NOT добавлять поля в прежние Run/state/read contracts. Native operators SHALL сохранять свои фактические minimum revisions.

#### Scenario: New field is submitted under extension four
- **WHEN** imports, layers, object point selector либо new public export shape поданы под прежним marker
- **THEN** соответствующая old schema отвергает input; новый binary не расширяет старую closed форму

#### Scenario: Unified result reaches the public boundary
- **WHEN** новый root компилируется, подготавливается и запускается
- **THEN** реальные emitted DTO проходят новые schemas; старые schemas и saved Runs остаются неизменными

### Requirement: Variant identity has an explicit b2 algorithm boundary
Unified root SHALL использовать algorithm b2 в `prifly-build-provenance/3`. Variant key SHALL учитывать exact source owner/content, author identity, effective point contract, settings и dependency variant keys до sealing. Он MUST NOT включать compiled refs или final package digest.

Package build key SHALL учитывать effective profile/values, declaration provenance и hashes влияющих source inputs. Compiled package version SHALL быть `0.0.0-b2.` с lower-case unpadded base32 build-key digest. Compiled component version SHALL использовать hash canonical tuple `[build_key, kind, author_id, author_version, variant_key]` с тем же prefix.

Existing b1 path MUST сохранять прежний tuple, inputs и meaning. Различные point policies MUST давать разные exact compiled refs. Одинаковый effective variant одного source owner внутри одной сборки SHALL иметь один compiled ref.

#### Scenario: Configured and passthrough variants coexist
- **WHEN** два uses одной author identity имеют разные point policies
- **THEN** provenance связывает их с разными b2 compiled versions; b1 fixtures прежнего `/4` остаются byte-identical

#### Scenario: Hash dependency would become recursive
- **WHEN** compiler формирует variant, build и package identities
- **THEN** variant keys вычисляются по source/dependency identities до compiled refs; final package digest не входит в собственные inputs

### Requirement: Unified capability is distinct from the two prior capabilities
Capability manifest SHALL объявлять `workflow_composition_with_points` только после реализации совместного поведения. Existing `workflow_composition` и `project_extension_points` MUST сохранять meaning. Их совместное наличие MUST NOT считаться доказательством нового mixed contract.

Новая возможность SHALL иметь author index row, reference с действительными fields и runnable example. Qualification SHALL отдельно проверять source candidate, exact published binary и consumer acceptance.

#### Scenario: Binary has both old capabilities
- **WHEN** binary сообщает оба прежних tokens, но не сообщает combined capability
- **THEN** tooling не считает его поддерживающим `/5` или public point exports

#### Scenario: Published binary is qualified
- **WHEN** exact release SHA прошёл verify/qualify и опубликован новый binary
- **THEN** replay повторяет mixed workflow и unchanged `/4` checks, сохраняя отдельный статус продуктовой приёмки

### Requirement: Project-owned naming inputs have additive closed versions

Новые declarations SHALL публиковаться в `prifly-project-profile/5`, questionnaire fields — в `project-questionnaire/5`, review/result — в `project-launch-summary/8` и `project-start/8`. Persisted naming snapshot SHALL использовать `authority-claims/5` и новую closed claims read форму. Его версия SHALL закреплять общий canonical UTF-8 JSON limit 128 KiB; новые author/CLI references MUST публиковать предел и typed overflow refusal. Это MUST NOT повышать существующие command/result/storage ceilings. Изменения nested claim views, continuation/recovery outputs и DTO MUST сопровождаться новыми closed versions во всех местах, где появляются новые поля.

Новые формы SHALL поддерживать совместное использование queue association и unified composition. Старые schemas, profiles `/2`–`/4`, Project DTO и claim contracts MUST сохранять bytes и meaning. Fresh init MUST NOT автоматически переводить existing profile на `/5`. Пути без новых данных SHALL сохранять прежний применимый wire version; source claim со snapshot SHALL выбирать новую форму даже после удаления policy.

Reader MUST поддерживать старые claims без snapshot. Reader, не поддерживающий `authority-claims/5`, MUST отвергать новый contract до ownership effects. Новая metadata MUST NOT добавляться в saved Run/state/read либо native definitions только ради naming. Если конкретный output включает новый nested claim, его новая версия SHALL публиковаться отдельно.

Canonical schema/Go artifacts SHALL проверять реальные emitted и persisted documents. Старые closed schemas MUST отвергать новые поля. Source sets остаются `openspec/specs/published-contracts/spec.md` и canonical JSON/Go artifacts; ownership не переносится. Historical bundles и evidence MUST оставаться неизменными.

#### Scenario: New profile data is submitted as profile four
- **WHEN** `worktree_naming.inputs` либо `naming_input` поданы с marker `/4`
- **THEN** старый contract отказывает; binary не включает новую семантику молча

#### Scenario: Named inputs coexist with queue and composition
- **WHEN** новый naming snapshot используется с queue selection и unified composition
- **THEN** новые closed DTO принимают все реальные поля, сохраняя queue identity и composition evidence

#### Scenario: Handover remains readable after policy removal
- **WHEN** profile больше не содержит naming policy, но передаваемый claim хранит новый snapshot
- **THEN** output использует новую closed форму; old schema не получает новых полей

#### Scenario: An old binary opens the new claim record
- **WHEN** reader поддерживает только `authority-claims/4`, а record использует `/5`
- **THEN** он отказывает до rename, release, cleanup или claim mutation

### Requirement: Schema migration имеет самостоятельные closed contracts
Request, plan, result и inspection миграции SHALL иметь собственные closed
versioned schemas. Нормативный machine shape MUST находиться рядом с Go types
и canonical schemas; Markdown MUST NOT заменять эти artifacts.
Authority package state с lifecycle generations и решениями SHALL использовать
новую `authority-packages/2`. Reader MUST поддерживать прежнюю `/1` без
приписывания ей новых полей. Переход MUST сохранять все существующие lifecycle
и trust facts. Старый binary MUST честно отказывать на неподдерживаемом state.

#### Scenario: Новое решение записывается в старую authority
- **WHEN** owner впервые применяет миграцию в authority с package state `/1`
- **THEN** движок атомарно сохраняет решение под `/2`, сохраняя исходные packages, reasons и историю

#### Scenario: Старый reader встречает миграцию
- **WHEN** reader без поддержки `/2` либо новой Run boundary открывает соответствующее состояние
- **THEN** он отказывает до исполнения и не игнорирует решение как неизвестное необязательное поле

### Requirement: Закреплённая миграция достигает собственной Run boundary
Run с SchemaMigrationBinding SHALL запечатываться новой opt-in state boundary
и читаться соответствующей новой read boundary. Проверка достижимости MUST
валидировать реально записанный Run против его опубликованного bundle.
Прежние Runs и bundles MUST оставаться неизменными. Run без binding MUST NOT
получать новое поле или новую версию только из-за наличия решения в authority.
Project summary/start с выбранной миграцией SHALL использовать новые closed
DTO boundaries; ответы без выбора сохраняют прежнюю совместимость.

#### Scenario: Новый Run использует миграцию
- **WHEN** Start создаёт Run с закреплённым решением
- **THEN** его schema version объявляет binding, public read его показывает, а старый bundle не принимает это как legacy state

#### Scenario: В authority есть решение, но Start его не выбирает
- **WHEN** обычный consumer запускается без migration binding
- **THEN** его state/read и Project DTO сохраняют прежнюю подходящую boundary

### Requirement: Qualification миграции отделяет generic и private acceptance
Release acceptance SHALL проверять native public CLI на fixed released binary:
исходный отказ, несколько shared schemas, apply, новый Run и последующие
admissions в той же временной authority. Regression SHALL покрывать старые
Runs, повторный revoke, несколько revoked suppliers, stale inputs, concurrency,
restart и прежние clean/remove/quarantine/dependency правила.
Отчёт MUST называть binary version/digest, fixtures, результаты и cleanup.
Успешное воспроизведение отказа MUST NOT объявляться квалификацией исправления.
Generic acceptance MUST NOT объявлять рабочую authority восстановленной.

#### Scenario: Generic fixture прошёл
- **WHEN** released binary завершает полный синтетический migration scenario
- **THEN** evidence подтверждает только generic scope; private authority acceptance остаётся отдельным решением её владельца

### Requirement: Параметры сборки имеют самостоятельные authoring contracts
Новые sidecars SHALL использовать закрытые `prifly-compile-parameters/1` и `prifly-compile-values/1` с опубликованными editor schemas. Feature SHALL требовать Project profile /3 либо более новую поддержанную версию с compiled variants. Profile /2 MUST явно отказать до sealing. Existing published bundles, workflow markers, Run wire forms и historical evidence MUST сохранять bytes и meaning. Source set остаётся `published-contracts` и canonical Go/JSON artifacts; ownership не переносится.

#### Scenario: Старый profile пытается применить параметр
- **WHEN** Project profile /2 читает sidecar нового контракта
- **THEN** compiler явно отказывает вместо замены схем под прежней identity

### Requirement: Сохранённый выбор имеет отдельные closed contracts
Состояние выбора, inspection и результаты commands SHALL иметь собственные versioned closed schemas.
Новый reader SHALL трактовать отсутствие объекта выбора как отсутствие настройки без записи при чтении.
Неизвестная версия MUST давать именованный отказ до использования выбора.
Новые Project summary/start поля происхождения SHALL публиковаться в новых DTO boundaries.
Старые public bundles MUST оставаться неизменными.

#### Scenario: Reader открывает старую authority
- **WHEN** объект выбора отсутствует
- **THEN** reader сохраняет прежний admission и не создаёт объект

#### Scenario: Новый summary содержит источник выбора
- **WHEN** prepare использует saved либо explicit migration decision
- **THEN** фактический JSON проходит новую closed schema; старый bundle не расширяется неизвестными полями

#### Scenario: Старый binary открывает новую настройку
- **WHEN** binary без поддержки настройки запускает workflow без разового flag
- **THEN** настройка не создаёт неявного разрешения; прежний migration admission сохраняет запрет без явно выбранного решения

### Requirement: Сохранение выбора не требует новой Run boundary
Run SHALL закреплять существующий SchemaMigrationBinding независимо от источника выбора.
Хранение настройки MUST NOT переписывать `authority-packages/2` или прежние Runs ради добавления launch выбора.
Run без migration binding MUST сохранять прежнюю подходящую boundary.

#### Scenario: Новый Run использует saved
- **WHEN** start принимает сохранённое решение
- **THEN** Run использует существующие migration state/read contracts с прежней семантикой binding

### Requirement: Оркестрация эпика и ожидание ресурса имеют явные границы совместимости

Включение оркестрации эпика и автоматического продолжения после ресурса SHALL требовать совместимых объявленных возможностей. Граф, снимок чтения, команды и сообщения хоста SHALL иметь опубликованные версионируемые формы. Если для записываемых фактов нужен новый Run state/read contract, принятый Run MUST использовать версию, которая их описывает. При отдельной записи authority её форма SHALL иметь собственную границу версии и явную привязку к Run.

Состояния и схемы ранее принятых Run, исторические bundles и их смысл MUST сохраняться. Несовместимый вход или хост SHALL получать объяснимый отказ до первого внешнего действия. Проверка SHALL валидировать фактический снимок и ответы CLI по опубликованным схемам, а также перечитывать прежние сохранённые Run.

#### Scenario: Новый контракт и прежние читатели

- **WHEN** новый Run закрепляет граф либо поддерживает сохраняемое ожидание ресурса, а прежний Run читается тем же выпуском
- **THEN** новый снимок и публичные ответы проходят проверку собственными версиями, а прежний Run сохраняет исходные байты и смысл

### Requirement: A choice pins its runtime decision evidence

WorkflowRevisionV9 and ChoiceDecisionV2 SHALL describe the new source and its durable evidence. Each evaluated decision reference identifies its definition and any matching ledger record by position and digest. The atomic choice event retains the Run, workflow invocation, activation and selected route. Reopening a Run SHALL preserve that evidence.

#### Scenario: Reopen after selection

- **WHEN** an observer reopens a Run after the choice committed
- **THEN** the event has the same route and exact answer evidence

#### Scenario: Continue with an already settled choice

- **WHEN** a reviewed continuation reuses a completed child invocation containing a choice
- **THEN** the reused activation and source Run identify the original choice event and exact ledger record
- **AND** a fresh choice reads only the new Run's own ledger

### Requirement: Изменение лимита эпика имеет собственные версии запроса и состояния

Core SHALL публиковать capability `epic_parallelism_control`, схему `EpicParallelismCommandV1` для `epic-parallelism-command/1` и схему `EpicStateV2` для `epic-state/2`. Действующий лимит SHALL храниться отдельным полем `parallelism` в `epic-state/2`. Исходный лимит остаётся в `epic-plan/1`. Существующие формы эпика, хоста и Run MUST сохранять опубликованные версии и формы.

#### Scenario: Действующий эпик с первой версией состояния

- **WHEN** новый Core читает эпик в `epic-state/1`
- **THEN** Core использует лимит утверждённого плана
- **AND** команда смены лимита или сверка чата с записью нового статуса `waiting_capacity` обновляет запись до `epic-state/2` с тем же планом

### Requirement: Имена эпика имеют собственные контракты

Формы `epic-launch-name/1` и `epic-chat-name/1` SHALL публиковаться отдельно от форм Run и хоста эпика. Проверка SHALL читать сохранённое имя запуска и действительный ответ CLI по их схемам. Источник требований — `openspec/specs/published-contracts/spec.md` и этот delta.

#### Scenario: Хост читает имя запуска

- **WHEN** хост получает имя до создания чата и затем запускает Run оркестратора
- **THEN** схемы принимают ответ CLI и сохранённую запись с ID этого Run
- **AND** сохранённые формы Run и `epic-host/1` сохраняют прежний контракт

### Requirement: Resolved cancellation использует существующие immutable facts

Reviewed recovery после отмены writer SHALL читать existing cancellation Stops, flags, `attempt.resolved` journal и resolution diagnostics без расширения historical closed shapes. Recovery plan/provenance SHALL использовать existing execute action; resolution MUST NOT публиковаться как accepted StepResult или revalidated candidate. Historical schema bundles и release evidence MUST оставаться неизменными.

#### Scenario: Старый source прочитан новым planner
- **WHEN** source записан прежним поддерживаемым binary с отменой и owner resolution
- **THEN** planner проверяет сохранённые immutable facts и может подготовить execute recovery без изменения source или его contract version

### Requirement: Строгая проверка сохраняет опубликованные формы и identity

Флаг проверки SHALL быть параметром проектной команды. Он MUST NOT входить в Build Identity, identities компонентов, SealedPackage, manifest, launch review digest, fingerprint команды Start или Run Binding. При равных входах успешный строгий Compile SHALL выпускать те же package bytes и provenance, что и обычный Compile.

Новая проверка MUST использовать существующий закрытый Problem и сохранять опубликованные схемы и их версии. Она MUST NOT вводить новые authoring поля, расширять требования при импорте или переоценивать сохранённые Runs. Прежние SealedPackage SHALL оставаться пригодными для обычных операций в пределах действующих версий и статусов доверия. Читатели Runs SHALL использовать закреплённые определения и существующие правила совместимости.

CLI SHALL объявлять поддержку через `project_strict_child_outcome_routes` в существующем `capabilities/2`. Эта запись SHALL означать наличие строгого флага в обеих командах. Она MUST NOT стать обязательной capability в manifest при сборке с флагом.

#### Scenario: Один граф собирается в двух режимах

- **WHEN** обычный и строгий Compile используют одинаковые входы и строгая проверка проходит
- **THEN** identity, manifest, provenance и файлы компонентов совпадают побайтно

#### Scenario: Повтор принятого Start указывает флаг

- **WHEN** повтор с тем же command ID меняет только флаг проверки и прежний результат доступен по правилам replay
- **THEN** CLI возвращает прежний результат без нового Run и без повторной проверки графа

#### Scenario: Открывается Run из старого пакета

- **WHEN** текущий Core читает или продолжает исполнение Run, закреплённого до появления флага
- **THEN** Core сохраняет прежние формы и использует закреплённый граф, включая его маршруты и прежние ошибки исполнения

### Requirement: Поддержка строгой проверки доступна автору и оператору

Сборка с обеими строгими командами SHALL объявлять `project_strict_child_outcome_routes` в существующем `capabilities/2`. Авторский справочник SHALL показывать поля маршрутов Call и Repeat, применимые ревизии и пример исправления. Эксплуатационный справочник SHALL показывать флаг, значение по умолчанию и соответствующий Problem.

#### Scenario: Автор сверяет поддержку установленного Core

- **WHEN** установленный Core объявляет `project_strict_child_outcome_routes`
- **THEN** обе проектные команды поддерживают флаг, а индексы автора и оператора ведут к примерам его использования

### Requirement: Привязка связанного Run имеет отдельную версию команды

Core SHALL публиковать закрытую схему `EpicCommandV2` для `epic-command/2` с действием `bind-run`. Существующая форма `epic-command/1` MUST оставаться доступной для прежних действий. Опубликованные схемы, прежние квитанции и сохранённые данные Run MUST сохранять свои версии и смысл.

#### Scenario: Действия эпика используют свою версию команды

- **WHEN** клиент читает опубликованные схемы команд и отправляет `bind-run` по `/2`, а затем `confirm` по `/1`
- **THEN** обе схемы доступны по своим именам и CLI принимает обе формы по их контрактам
- **AND** `bind-run` в форме `/1` получает отказ до изменения привязки
