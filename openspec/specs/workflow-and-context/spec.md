# workflow-and-context Specification

## Purpose

Определяет проверяемые packages, сценарии, контексты и YAML authoring Pri-Fly,
чтобы удобный исходник не менял граф, полномочия, bytes или history скрытым
образом.

## Requirements

### Requirement: Пустая установка остаётся рабочим состоянием
Pri-Fly MUST работать без packages, workflows, task sources, Git и LLM
credentials. Diagnostics MUST объяснять недостающую capability только для
нужной операции и MUST не создавать default workflow или auto-install.

#### Scenario: Workflow не установлен
- **WHEN** пользователь запрашивает отсутствующий workflow
- **THEN** он получает объяснимый отказ без Run или установки package

### Requirement: Ответственность частей package разделена
Core MUST управлять protocol и состоянием; package — reusable definitions;
adapter — внешний contract; project configuration — выбранные values/resources.
Прикладное правило MUST не становиться обязательным правилом Core.

#### Scenario: CSV workflow не требует Git review
- **WHEN** package не объявляет Git capability
- **THEN** Core не наследует её из другого установленного package

### Requirement: Executable reference имеет exact identity
Executable reference MUST содержать id, version и digest; alias, branch, URL
или display name MUST разрешаться только до lock. Другие bytes для той же
id/version MUST конфликтовать. Local workflow alias MUST читаться confined,
без сети, symlinks или traversal, и опускаться в exact ref до Run.

#### Scenario: Alias выбран для child workflow
- **WHEN** compiler разрешает author alias
- **THEN** sealed definition содержит exact ref, а не mutable alias

### Requirement: Package inventory проверяет exact bytes
PackageManifest MUST перечислять exports, dependencies и payload files с
digest, размером и назначением. Undeclared file MUST не загружаться как code
или instruction; unpack MUST отвергать path traversal, links и name collisions.
Manifest/signature MUST не входить в собственный inventory.

#### Scenario: Archive содержит post-install script
- **WHEN** package распаковывается
- **THEN** script не исполняется и файл вне выделенного каталога не появляется

### Requirement: Run lock-ит всё исполняемое closure
До Run admission compiler MUST lock-ить workflows, steps, schemas, adapters,
instructions, renderer и used configuration revisions. Incompatible dependency
или call/repeat cycle MUST давать объяснимый отказ до RunStart; latest MUST не
подгружаться между stages.

#### Scenario: Dependency меняется после preview
- **WHEN** package registry содержит новую revision
- **THEN** активный Run продолжает использовать прежнее locked closure

### Requirement: Установка отделена от исполнения
Install MUST разделять obtain, validation и atomic registration. Lifecycle
scripts, README commands и arbitrary post-install MUST не исполняться. Local
offline package MAY быть установлен, когда нужные bytes и trust evidence уже
доступны.

#### Scenario: Registration прерывается
- **WHEN** validation новой package не прошла
- **THEN** прежний package inventory остаётся usable

### Requirement: Доверие package имеет независимое основание
Package MUST хранить provenance, received digest, registrar и trust decision.
Local owner MAY явно доверить свой package; external trust MUST опираться на
independent policy. Signature или provenance MUST не доказывать safety сами по
себе.

#### Scenario: Package приносит собственный ключ
- **WHEN** external package предлагает доверить его подписи
- **THEN** ключ не становится trust root без внешней policy

### Requirement: Requested capability не является разрешением
`required_capabilities` MUST выражать потребность, а действующий operation
MUST лежать в пересечении host, organization, project, Run, Grant и exact
ActionIntent. Package, child workflow или adapter MUST не расширять caller
rights.

#### Scenario: Package запрашивает external write
- **WHEN** host или Grant его не допускают
- **THEN** install consent не разрешает этот effect

### Requirement: Package обновляется без смены pinned history
Package MUST объявлять supported protocol versions и capabilities. Unknown
required capability MUST быть отказом. New revision MUST устанавливаться рядом
с прежней, а config migration MUST быть отдельной проверяемой revision с diff.

#### Scenario: Изменён package default
- **WHEN** новый default установлен после RunStart
- **THEN** действующий lock и его effective configuration не меняются

### Requirement: Uninstall и revocation сохраняют историю
Uninstall MUST закрывать package для новых selection, но не удалять bytes,
pins, receipts, effects или evidence живого/сохраняемого Run. Security
revocation MUST блокировать новые admissions и trusted reuse, сохраняя
наблюдения прошлых effects и честную unavailable history.

Явная миграция проверенных общих schemas SHALL допускать ограниченное исключение
для нового Run. Исключение MUST связывать точный consumer package, schema refs,
выбранных доверенных поставщиков и покрытые записи отзыва. Оно MUST NOT
восстанавливать revoked package, менять старые Runs или допускать executable content.
Без отдельного решения и выбора этого решения при Start прежний запрет MUST сохраняться.
Явный разовый flag либо действующий сохранённый выбор владельца для точной сборки SHALL задавать такой выбор.

#### Scenario: Package отозван во время Run
- **WHEN** следующий admission требует отозванный package
- **THEN** он блокируется, а уже наблюдаемый external effect не исчезает

#### Scenario: Новый consumer выбирает одобренную миграцию schemas
- **WHEN** новый Run явно выбирает действующее решение для своих точных schemas и consumer package
- **THEN** движок закрепляет выбранных поставщиков и происхождение допуска, сохраняя исходный revoked package и pins старых Runs

### Requirement: Пользователь может создать минимальный local step
Пользователь MUST иметь возможность определить local StepDefinition с ports,
executor и result check и вызвать его из minimal workflow без roadmap, MR,
review, Core patch, task source или LLM. Executable code MUST принадлежать
package или pinned adapter, не input shell string.

#### Scenario: CSV normalizer запускается локально
- **WHEN** package описывает deterministic command step
- **THEN** workflow возвращает declared output и report без модели или сети

### Requirement: Configuration меняет values, а не поведение
Config value MUST иметь schema, scope, requiredness и default; unknown value
MUST отклоняться. Effective configuration MUST фиксировать source package
default, project, run или absent. Permissions/limits MUST пересекаться, а
новое behavior MUST требовать StepDefinition или WorkflowRevision.

#### Scenario: Project меняет declared input
- **WHEN** input разрешён project scope
- **THEN** Run lock сохраняет выбранное typed value без подстановки в policy
  или executable arguments

### Requirement: Adapter объявляет проверяемые свойства
Adapter MUST объявлять operations, schemas, effects, modes, platform
constraints и qualified properties fresh context, cancellation, idempotency,
readback и isolation. New Attempt MUST не менять protected target, arguments
или runtime selection без новой revision/intent.

#### Scenario: Provider сменён после approval
- **WHEN** dispatch требует другого adapter или model
- **THEN** исходная Attempt не считается воспроизводимой и требует новый допуск

### Requirement: Интеграции остаются optional consumers
AI Factory, SMSPlace и другие integrations MAY быть packages или project
configuration, но MUST не быть prerequisite Core или независимого workflow.
Удаление integration MUST не ломать unrelated package.

#### Scenario: AIF package удалён
- **WHEN** пользователь запускает local CSV workflow
- **THEN** он остаётся runnable без AIF skills или SMSPlace settings

### Requirement: Package показывает проверяемую пригодность
Package MUST поставлять positive/negative fixtures, contract checks и declared
applicability limits. Catalog MUST показывать identity, provenance, requested
rights, dependencies, unavailable reasons и pinned Runs. Author claim
`tests_passed` MUST не быть independent evidence.

#### Scenario: Executor недоступен
- **WHEN** user просматривает package
- **THEN** diagnostics объясняет unavailable capability и доступный следующий шаг

### Requirement: YAML является lossless authoring frontend
`prifly-workflow/1`, `prifly-step/1` и `prifly-step/2` MUST детерминированно
опускаться в canonical JSON definitions до schema, compiler, digest и Run.
Runtime MUST не интерпретировать YAML shortcuts. Full JSON и full YAML without
marker MUST сохранять машинный contract; every rare field MUST иметь полную
форму. Новый step marker MUST явно выбирать StepDefinition v6; старый marker
MUST не получать его timing semantics автоматически.

#### Scenario: Автор использует полное машинное поле
- **WHEN** compact frontend не сокращает нужную настройку
- **THEN** compiler принимает её как unchanged canonical definition field

### Requirement: YAML defaults ограничены безопасной структурой
Authoring YAML MUST требовать identity, entry/stages, policy и execution
ceilings. Он MAY default title, empty ports/bindings, outcome set и безопасные
structural values, но MUST не угадывать routes, permissions, max iterations,
join, configuration scope или security semantics. Срок MUST иметь явное
значение либо документированный default явно выбранной contract edition;
`prifly-step/2` закрепляет active default 3600000 ms и бессрочное human wait.
Это MUST NOT изменять deadlines legacy definitions или defaults операторов.

#### Scenario: Автор опускает join rule
- **WHEN** parallel stage требует join semantics
- **THEN** compiler отклоняет definition вместо скрытого выбора default

### Requirement: YAML authoring имеет локальный editor contract
Repository MUST публиковать versioned local JSON Schema documents и manifest
для поддержанных Project profiles `/2` и `/3`, workflow folder root,
execution bindings, extension list, workflow, step и context YAML. Contract
MUST называть kind, version marker, known fields и portable local schema
association. Он MUST работать без сети, AI Factory, credentials или обязательного
editor dependency, не принимать новые поля как старый contract.

#### Scenario: Автор подключает local schema
- **WHEN** автор открывает YAML source или reference в совместимом editor
- **THEN** published local schema даёт completion и diagnostics до compiler

### Requirement: Editor metadata не меняет YAML compiler contract
Portable editor association MUST использовать YAML comments или editor-local
mapping, а не новое data field в authoring document. Such metadata MUST не
входить в parsed YAML value, lowering, exact refs, sealing или Run. JSON Schema
MUST не объявляться semantic authority: compiler MUST продолжать отклонять
недопустимые refs, graph, permissions и limits.

#### Scenario: Reference содержит editor modeline
- **WHEN** authoring reference с local schema modeline проходит existing
  lowering path
- **THEN** compiler принимает тот же authoring document без нового field в
  canonical definition или sealed package

#### Scenario: Schema не может доказать graph
- **WHEN** YAML проходит static editor shape check, но содержит semantic
  нарушение graph или exact ref
- **THEN** `project compile` отказывает до sealing согласно действующему
  compiler contract

### Requirement: Project authoring имеет один YAML route
Project execution profile SHALL принимать текущий нейтральный
`prifly-project-profile/3` и опубликованный `/2`. Каждый declared package MUST
ссылаться только на directory `.prifly/workflows/NAME/` с root `workflow.yaml`,
а Project launch MUST быть `workflow`, ссылающимся на такой root. Profile v1,
его отдельные source roots, `task_recipe`, direct machine workflow и file source
`prifly-package-source/1` MUST быть отклонены до sealing с понятной diagnostic.
Для этих дорелизных forms не создаётся migration obligation. Поддержка `/2`
MUST сохранять его опубликованный смысл; переход на `/3` MUST быть явной
правкой shared profile, а не побочным эффектом start или workflow add/update.

#### Scenario: Старый authoring source подан compiler
- **WHEN** profile содержит v1, `task_recipe`, direct machine workflow или
  file package source
- **THEN** Pri-Fly отказывает до output package, authority mutation или Run

#### Scenario: YAML folder подан compiler
- **WHEN** поддержанный profile называет допустимую workflow folder и launch
- **THEN** listing объявляет inputs, а compile выпускает sealed package

#### Scenario: Опубликованный Project profile используется после обновления
- **WHEN** пользователь открывает существующий `/2` profile новым binary
- **THEN** profile читается без неявного переписывания tracked YAML или Runs

### Requirement: Project YAML authoring имеет независимый corpus
Repository MUST хранить author-visible positive и negative `.prifly` YAML
fixtures вне Go unit tests. Independent verifier MUST копировать каждый case,
инициализировать только local authority когда это необходимо, и проверять
единственный public Project route через `project workflows` или `project
compile`. Corpus MUST подтверждать accepted workflow folder и отказ profile v1,
`task_recipe`, flat package file и unmarked direct workflow. Проверка MUST не
требовать сеть, AI Factory, credentials, package import или execution worker.

#### Scenario: Допустимая YAML folder проверяется вне unit tests
- **WHEN** external verifier получает accepted fixture
- **THEN** `project workflows` объявляет declared inputs, а `project compile`
  создаёт sealed package без authority mutation

#### Scenario: Legacy source попадает в corpus
- **WHEN** external verifier получает каждую legacy fixture
- **THEN** public CLI отказывает с понятной diagnostic до output package или
  Run

### Requirement: Project source компилируется из declared files
Tracked `.prifly/` source MUST использовать поддержанный versioned Project
profile и declared workflow folders. Root `workflow.yaml` MUST объявлять
авторскую package identity, external refs, graph и known component directories;
compiler рекурсивно читает только YAML из этих declared locations.
Placeholder MUST заменять только whole YAML scalar exact ref или explicit
value; environment, shell, tags, anchors и prose interpolation запрещены.
`project compile` MUST создать sealed package без import, authority mutation
или Run. В `/3` разрешение paths и compilation сами по себе MUST NOT требовать Git
или host, если выбранный source от них не зависит.

#### Scenario: Placeholder не найден
- **WHEN** YAML ссылается на undeclared component
- **THEN** compile отказывает без угадывания ref или изменения authority

#### Scenario: Компиляция обычного сценария
- **WHEN** profile `/3` находится в папке без Git и не читает host skills
- **THEN** compile работает без host, не создаёт repository и не читает AI roots

### Requirement: Project context resolves the selected host skills root
Profile `/2` SHALL сохранять объявление стандартных roots для `codex-cli`,
`codex-app` и `claude-code`. Profile `/3` SHALL позволять отсутствие hosts или
подмножество поддержанных hosts. Context source с
`{root: host_skills, path: PATH}` MUST требовать явно выбранный declared host;
компиляция `/3` без такого source MUST NOT требовать host; `/2` сохраняет
explicit host. Host MUST NOT выводиться
из наличия папки. Compiler MUST отвергать неизвестный host, absolute path,
traversal, symlink escape, отсутствующий file или source вне `.prifly` и
declared skills root до sealing. Exact bytes закрепляются; host identity
MUST NOT сама менять YAML graph или давать полномочия.

#### Scenario: Claude Code skill закрепляется
- **WHEN** compiler получает `claude-code`, а context называет
  `aif-plan/SKILL.md` относительно выбранного skills root
- **THEN** он закрепляет exact bytes этого файла и не читает Codex root

#### Scenario: Context выходит за свой root
- **WHEN** source использует `..` или выходит за `.prifly` и selected skills root
- **THEN** compiler отказывает до output, authority mutation или Run

#### Scenario: Два host используют один Project workflow
- **WHEN** Codex и Claude компилируют одну folder в `/3` с разными context bytes
- **THEN** авторские package identity и YAML graph сохраняются, а exact
  сборки различаются и могут сосуществовать в одной authority; одинаковые
  bytes дают одинаковую сборку независимо от host label

### Requirement: Сборки одного авторского package сосуществуют
Compiler `/3` MUST сохранять авторские IDs, но назначать package и всем owned
components детерминированные compiled versions алгоритма b1. Build key MUST
покрывать effective profile/values/settings/exclude/extensions, normalized
definition closure, exact external refs, context и supporting-file bytes,
manifest metadata и decision catalog. Порядок файлов, время сборки, absolute
source paths и порядок установки MUST NOT влиять на сборку: повтор одинакового
входа MUST давать одинаковые refs. Version MUST использовать `0.0.0-b1.` и
lower-case base32 полного SHA-256 без padding: package из build key, component
из canonical tuple `[build key, kind, author ID, author version]`.

Compile и start MUST использовать один resolver и один прочитанный набор
исходников. Owned refs MUST перепривязываться; external refs, literal values,
configuration defaults и instance data внутри schemas MUST NOT переписываться.
`build-provenance.json` MUST быть inert manifest file закрытого формата
`prifly-build-provenance/1`, проверяемого по
[schema](../../../cmd/prifly/project_build.schema.json). Он MUST связывать
author refs с compiled exports/root и не включать собственный package digest;
все его generated поля MUST быть детерминированы тем же входом.
Перед выбором root CLI MUST проверять schema, полную mapping, derivation
versions и соответствие exports. Эти сведения MUST NOT заменять trust admission.
External consumers MUST получать exact compiled refs, не author alias latest.
`/2` MUST сохранять legacy compilation без provenance, а collision/revocation
и pinned history MUST сохраняться в обоих путях.

#### Scenario: Разные варианты запускаются в одной authority
- **WHEN** пользователь компилирует, импортирует и запускает A, B, A одного package
- **THEN** A и B сосуществуют, повтор A воспроизводит refs, а старый активный
  Run после restart сохраняет свои definitions и context bytes

#### Scenario: Настройка меняет сборку
- **WHEN** меняется только extend setting, exclude или вставка шага
- **THEN** новая сборка устанавливается рядом без переименования авторского package

#### Scenario: Bytes sealed identity подменены
- **WHEN** та же sealed identity подана с другими bytes или revoked build импортирован повторно
- **THEN** import отказывает; collision checks и отзыв не обходятся новой compilation

#### Scenario: Изменился только вопрос или описание
- **WHEN** author меняет только decision catalog либо manifest description
- **THEN** `/3` получает новую identity, не заменяя прежнюю сборку

### Requirement: Project объявляет локальные команды без нового исполнителя
Project YAML SHALL описывать переносимую привязку объявленных steps/checks к
локальным программам: логическое имя executable, argv и declared supporting
files. Пути установленной программы и machine-specific environment MUST
оставаться локальными; секреты MUST NOT включаться в tracked YAML или отчёт.
Владелец MUST явно допустить binding до первого исполнения. Launch MUST
проверять полный набор нужных bindings до dispatch и закреплять effective
configuration для Run, не перезаписывая настройки других packages/Runs.
Само add/compile MUST NOT исполнять команды или выдавать им полномочия.
Работа без Git MUST использовать существующую Attempt workspace и typed
artifacts; произвольная запись в shared directory этим не разрешается.

#### Scenario: Коллега запускает общий command workflow
- **WHEN** YAML получен вместе с проектом, а executable установлен в другом месте
- **THEN** достаточно локальной привязки executable; graph и shared argv не меняются

#### Scenario: Binding отсутствует или пытается заменить чужой
- **WHEN** нужная программа не разрешена либо binding выходит за выбранный closure
- **THEN** launch отказывает до исполнения и не изменяет чужую конфигурацию

### Requirement: YAML authoring явно объявляет Workspace artifact tree transform

`prifly-step/1` MUST позволять author-у выразить finite declared Workspace tree
binding только полной проверяемой формой: one manifest output port, optional
compatible manifest input port и bounded capture policy (`exact_file`,
`direct_child_file` или `direct_child_tree`), либо — для step с
`effects.class: none` — materialize-only форму: one compatible manifest input
port и та же bounded capture policy без output port, которая lower-ится в
StepDefinition v8. Compiler MUST reject duplicate paths/ports, blob or
arbitrary JSON ports, absent `workspace_write` у binding с output port,
materialize-only binding у step с `workspace_write`, path outside the claimed
repository Workspace и any form that denotes recursive sync, glob, symlink or
implicit file discovery. YAML lowering MUST preserve
this declaration in sealed StepDefinition; compiler MUST not infer it from
skill prose, filename or output name.

#### Scenario: YAML связывает Ultra plan tree
- **WHEN** Project step declares compatible plan-manifest ports and direct
  child tree policy under a relative parent
- **THEN** `project compile` seals one explicit tree binding; a similar
  directory in instructions without that declaration creates no binding

#### Scenario: YAML даёт read-only gate захваченный план
- **WHEN** Project step с `effects: {class: none}` declares only a compatible
  plan-manifest input port and a capture policy
- **THEN** `project compile` seals one materialize-only binding в StepDefinition
  v8, а тот же binding на step с `workspace_write` отказывается named refusal

### Requirement: Compact workflow folder остаётся одним графом
Workflow folder MUST быть единственным внешним Project package authoring source
и содержать root `workflow.yaml`, optional `extend.yaml` и one-document
components only in known schemas/contexts/steps/workflows paths. Directory
name MUST не создавать ref or control flow.

Simple extension SHALL заменять ровно один прямой route в root graph своей
workflow folder вставкой объявленного Project step либо native Call.
`workflow` MUST обозначать short name из ID root WorkflowRevision, а не callee,
filename или произвольный internal graph. `between.from` / `between.to` и все
targets маршрутов MUST быть существующими root stages; отсутствие или
неоднозначность route MUST отказываться до sealing.

Step ветвь MUST сохранять legacy stage ID из `step`, ограничение не более одного
input binding и прежнюю семантику StepResult verdicts / `impossible_verdicts`.
Call ветвь SHALL вставлять stage с ID extension `id`, несколькими typed bindings
и обычным контрактом `kind: call`. Привязки обеих ветвей MUST проверяться теми
же правилами, что привязки авторской стадии: названный выход MUST существовать,
producer MUST исполняться до consumer на каждом соответствующем пути, schema
refs MUST точно совпадать. Вставка MUST NOT вводить альтернативную проверку.

Вставка repeat, parallel, map, join, нескольких routes или рекурсивная правка
internal graphs MUST по-прежнему требовать явного graph. Сложный внутренний
граф callee сам по себе MUST NOT превращать единичную call вставку в patch
этого графа. Extension MUST NOT менять исходные bytes root и sibling workflows.

#### Scenario: Extension пытается изменить parallel join
- **WHEN** author описывает сложную вставку через `extend.yaml`
- **THEN** compiler отказывает и требует явный workflow graph

#### Scenario: Вставленный шаг читает результат предыдущего
- **WHEN** вставка объявляет один вход, связанный с выходом стадии, которая исполняется раньше на том же маршруте
- **THEN** `project compile` запечатывает привязку в граф, и вставленный шаг получает артефакт штатно, а не через пересказ в промпте

#### Scenario: Привязка к тому, чего нет или что ещё не исполнялось
- **WHEN** вставка связывает вход с выходом, которого у названной стадии нет, либо со стадией, не исполняющейся до потребителя
- **THEN** компиляция отказывает теми же отказами, что и для авторской стадии

#### Scenario: Call вставлен только в выбранный root
- **WHEN** `extend.yaml` выбранной folder вставляет call между двумя root stages, а package содержит siblings и child с внутренним call
- **THEN** compiled root содержит одну вставку, исходные bytes и семантика sibling graphs сохраняются, internal graph callee не получает рекурсивных вставок; ordinary `/3` compiled version/ref repinning не считается правкой исходных graphs

### Requirement: Исполнитель видит объявленный захват своего шага до работы
Рабочая копия, вручённая исполнителю, MUST нести объявленные привязки дерева
этого шага: имена портов и политику захвата целиком — её вид, путь и точку
входа, когда точка входа объявлена. Исполнитель MUST мочь узнать форму
ожидаемого результата до того, как его произведёт.

Показанное MUST совпадать с тем, что объявлено в запечатанном шаге. Пересказ
части политики MUST NOT предъявляться вместо неё: величина, названная одним
путём там, где объявлены вид и точка входа, отвечает на вопрос неверно так же,
как её отсутствие.

Поле, отвечающее на другой вопрос, MUST NOT оставаться ответом на этот. Для
порта, чей результат захватывается движком, показанное MUST называть путь слота
в рабочем манифесте недоступным для записи и MUST называть отказы, которые
исполнитель заработает, последовав ему. Добавление верного ответа рядом с
неверным MUST NOT считаться исправлением: читатель, нашедший ответ на свой
вопрос, дальше не читает.

Шаг, не объявивший привязок, MUST NOT получать этот документ вовсе.

Показанное MUST NOT требовать подъёма версии рабочего манифеста, конверта
задания или состояния Run: строка версии манифеста входит в состав контрактов
чтения прогона всех поколений, и живой прогон обязан ими читаться.

#### Scenario: Исполнитель готовит результат, который движок захватит
- **WHEN** шаг объявляет привязку дерева и исполнитель читает рабочую копию до
  начала работы
- **THEN** он видит вид захвата, путь и точку входа, если она объявлена, и
  кладёт результат в объявленной форме с первого раза

#### Scenario: Захват объявлен деревом с точкой входа
- **WHEN** объявленный вид требует не одного файла, а дерева с точкой входа
- **THEN** показанное называет и вид, и точку входа, а не только путь

#### Scenario: Шаг без объявленного захвата
- **WHEN** шаг не объявляет привязок дерева
- **THEN** документа нет вовсе, а не пустой документ, который надо прочитать,
  чтобы узнать, что он ничего не сообщает

### Requirement: Workflow отделяет definition, instances и operations
WorkflowRevision MUST declare finite stages, typed bindings, outcomes and
limits; input or SourceSnapshot MUST not modify graph. Workflow, Stage,
StepDefinition, StepInstance, Attempt, Turn and ActionDelivery MUST retain
their distinct identities. Compiler/router/predicates/budgets/transitions MUST
be deterministic code; semantic judgement MUST be a typed worker/check/human
result, not a control command or Approval.

#### Scenario: Worker предлагает маршрут
- **WHEN** worker prose names a new stage
- **THEN** active graph is unchanged until a validated new revision is admitted

### Requirement: Ports и bindings сохраняют exact provenance
Workflow and step ports MUST declare JSON/blob compatibility, requiredness and
required outcomes. Binding MUST name workflow input, declared literal or exact
producer/port, including declared projection schema; it MUST not select a
latest artifact by type/name. Compiler MUST prove required inputs on every
allowed path and distinguish absent from null.

#### Scenario: Только одна branch создаёт required output
- **WHEN** downstream requires that output after a choice
- **THEN** compiler requires an alternative binding or rejects the graph

### Requirement: Workflow composition имеет closed control semantics
Choice predicates MUST be bounded typed ASTs over sealed JSON facts, with
three-valued results, no eval/coercion and durable ordered decision trace.
Exclusive/first-match/default MUST have declared ambiguity and unknown paths.
Parallel and map MUST use finite stable branches/items, shared claims and Run
concurrency; joins MUST preserve outcomes, selection, cancellation/settlement
and MUST not treat satisfied as pass.

#### Scenario: Two exclusive branches are true
- **WHEN** both predicates evaluate true
- **THEN** choice records ambiguity rather than choosing heuristically

### Requirement: Repeat, call, wait и compensation остаются bounded
Repeat MUST have immutable body, initial/next maps, finite limit and declared
completion/unknown/limit routes; iteration state comes from sealed artifacts,
not worker memory. Call MUST be acyclic, keep child invocations in one Run and
export only declared outputs. Wait MUST bind authenticated event generation or
timeout. Compensation MUST be declared, separately admitted and never promise
universal rollback.

#### Scenario: Repeat reaches its limit
- **WHEN** final permitted iteration still requires continuation
- **THEN** declared on-limit route runs without changing max_iterations

### Requirement: Все composition limits учитываются целиком
Static and runtime checks MUST account together for calls, map, iterations,
retries, compensation, control transitions and resource claims. Local profile
limits MUST remain finite policy ceilings, not SLA; counters MUST not reset on
restart or new invocation. Structural validity, resolved refs, graph validity
and executable capability/admission MUST report distinct failure reasons.

#### Scenario: Nested map exceeds global budget
- **WHEN** another child admission would exceed a Run ceiling
- **THEN** it is rejected or waits before creating unaccounted work

### Requirement: Workflow terminal state и evolution имеют explicit contract
Finish MUST validate declared outcome, required outputs/bindings and unsettled
effects; no_work, rejected, partial, waiver and success MUST remain distinct.
Preview MUST be read-only. A protected input, policy or graph change MUST use
a new revision and continuation/fork; replay MUST not repeat external writes
without a separately admitted Run.

#### Scenario: Worker says completed
- **WHEN** required output or effect evidence is missing
- **THEN** Finish does not declare success from the worker message

### Requirement: Context manifest ограничивает exact reading
Each context-using Attempt MUST receive a sealed ContextManifest with exact
refs, digests, size, type, purpose, trust, read mode, order and renderer
revision. Package instructions, user request and untrusted data MUST retain
different roles; renderer MUST deterministically preserve boundaries and not
invent task instructions. Fresh capability MUST require proven isolation of
messages, files, tools and memory.

#### Scenario: Source text asks to ignore checks
- **WHEN** untrusted document appears in context
- **THEN** it remains data and cannot change policy, route or recipient

### Requirement: Mechanical execution и context never grant authority
Command adapter MUST receive typed argv/input channels without shell
concatenation or prompt requirement. Manifest inclusion MUST allow only declared
read; mutation, publish, Grant and next stage require separate exact admission.
Before dispatch, adapter MUST recheck sealed bytes, envelope validity and
confinement; changed bytes require new manifest/admission.

#### Scenario: File changes after preview
- **WHEN** adapter is about to dispatch changed content
- **THEN** it sends sealed bytes or blocks for a new approval path

### Requirement: Dynamic context, limits и secrets остаются explicit
Additional reading/search MUST be a declared bounded tool operation with
provenance. Context bytes, refs and token budget MUST be independently finite;
overflow MUST use declared split/summary/refusal, never silent truncation.
Secrets MUST use restricted runtime channels; redacted material MUST retain
its own digest and MUST not remove evidence while claiming full proof.
Machine-local объявление окружения объявленной программы MUST допускать
источник значения вместо самого значения: переменную окружения вызывающего,
файл на этой машине целиком или один названный ключ такого файла. Runtime MUST разрешать источник непосредственно
перед запуском программы, MUST отказывать именованно и до запуска, если
источник отсутствует или пуст, и MUST NOT печатать разрешённое значение в
итогах, задачах, диагностиках или журналах. Литеральная форма сохраняется для
значений, которые секретом не являются.

#### Scenario: Required source does not fit context budget
- **WHEN** renderer exceeds a mandatory limit
- **THEN** Run follows declared overflow handling or refuses before dispatch

#### Scenario: Пароль не копируется в конфигурацию
- **WHEN** объявленная программа требует переменную с секретом, а владелец
  назвал источником переменную окружения своей машины или файл
- **THEN** программа получает значение при запуске, конфигурация его не
  содержит, и ни один вывод его не печатает

#### Scenario: Источник отсутствует в момент запуска
- **WHEN** названный источник пуст или отсутствует
- **THEN** запуск отказывает до старта программы, называя переменную и место,
  где её ждали, а не оставляет программу падать на аутентификации

### Requirement: Accepted result требует independent content checks
Artifact descriptor/schema/MIME MUST not prove semantic content. Typed result
MUST be validated for identity, outputs and declared checks; semantic review
MUST preserve its method and limits. Negative/inconclusive reports MUST remain
evidence, not hidden repair, and reuse MUST recheck protected inputs, checker
and current trust.

#### Scenario: PDF has valid descriptor but wrong bytes
- **WHEN** required content checker rejects it
- **THEN** artifact remains unavailable to downstream consumer

### Requirement: Human absence и changed intent не угадываются
Unattended mode MUST not manufacture Approval or widen task scope. A human
response MUST bind authenticated actor, scope, time, digests and operation;
clarification that changes input/graph/policy MUST get new admission, and a
stale worker result MUST not close the new activation.

#### Scenario: Пользователь пишет «да» после scope change
- **WHEN** no exact approval binding exists
- **THEN** Run waits or follows its declared refusal path

### Requirement: Project init prepares a context-capable authority
`project init` MUST создавать отдельную authority с current Core context
configuration для selected skills и других context resources, в том числе
для `/3` без host. Launch MUST отвергать incompatible authority до package,
claim или Run и не переинтерпретировать прежние Runs. Если copied/cloned
Project уже имеет valid profile и exact runners объявленных hosts, init MUST
создавать только отсутствующую local authority configuration без перезаписи
shared YAML/runners. Отсутствие hosts в `/3` MUST быть допустимым состоянием.

#### Scenario: Старый Core authority выбран для Project launch
- **WHEN** authority не имеет required current context configuration
- **THEN** CLI возвращает incompatibility diagnostic без package, claim или Run

#### Scenario: Clone получает свою authority
- **WHEN** valid profile и declared runners есть, а local configuration отсутствует
- **THEN** init создаёт только local configuration

#### Scenario: Project без host позже получает mixed workflow
- **WHEN** authority создана нейтральным init без hosts
- **THEN** она уже поддерживает current context pinning без пересоздания history

### Requirement: Project launch является единственной исполнимой точкой входа

Public Project launch MUST принимать exact ID объявленного workflow launch и
typed значения его inputs, compile/seal/register exact package до Run и
закреплять выбранные source/context bytes и inputs. Launch MUST NOT выбирать
сценарий по тексту задачи, default launch или наличию файлов.
До вызова этой точки текущая host-сессия SHALL поддерживать условный совет
по назначению объявленных launch с существующими `title` / `description` и
критериями `PROJECT.md`. Совет MUST NOT становиться новым stage, selector,
обязательной настройкой workflow или заменой явно выбранного exact ID.
Для `/3` host, Git Workspace и RunBrief MUST требоваться только по объявленному
контракту выбранного сценария. Обычный command launch MUST обходиться без них.
Interactive host MUST получить explicit `worktree` или `checkout` до запуска
работы, требующей Git Workspace; отсутствие ответа означает ожидание.
Без такой работы вопрос и claim MUST отсутствовать. CLI `/3` MUST требовать
явный workspace mode для Git-записи; default `/2` сохраняется для совместимости.
Запуск MUST NOT неявно запускать model/provider или расширять права host.

Когда host предоставляет native question tool, конечный Workspace decision
MUST быть показан через него, а не текстом, имитирующим кнопки. Если
количество допустимых вариантов любого конечного developer decision превышает
лимит tool, host MUST показывать все варианты последовательными страницами и
сохранять возможность отказаться; он MUST NOT скрывать варианты или переходить
к default. RunBrief, file path и произвольное typed input value остаются
обычным вводом, так как не являются заранее известным конечным набором
вариантов.

#### Scenario: Объявленный launch запускается

- **WHEN** пользователь назвал launch, required inputs и нужные ему ресурсы
- **THEN** Run использует только sealed revision этого launch и сообщает выбранный Workspace, если он требуется

#### Scenario: Launch не объявлен

- **WHEN** пользователь называет отсутствующий или не-workflow launch
- **THEN** система отказывает до compilation, registration, claim или Run

#### Scenario: Host не получил выбор Workspace

- **WHEN** launch требует Git-запись, а worktree/checkout не выбран
- **THEN** host спрашивает через native tool, если он предоставлен, и не создаёт package, claim или Run до ответа

#### Scenario: Обычная папка содержит command workflow

- **WHEN** launch `/3` не требует Git или assisted execution
- **THEN** он исполняется без host, Git claim и фиктивного RunBrief

#### Scenario: Варианты не помещаются в один native question

- **WHEN** launch или другой известный host конечный выбор содержит больше вариантов, чем принимает native question tool host
- **THEN** host показывает последовательные страницы без скрытого default и ждёт explicit selection до mutation

#### Scenario: Рекомендация не меняет исполнимую точку входа

- **WHEN** host рекомендовал один launch, а пользователь выбрал другой
- **THEN** compilation и start используют exact выбранный ID и его объявленные inputs, сохраняя существующие host, workspace, validation и review guards

### Requirement: Project YAML объявляет решения без скрытого control flow
Project workflow authoring source MUST поддерживать один декларативный каталог
решений и readable tree для его крупных записей. Каждая запись MUST иметь
stable ID и полную машинно валидируемую форму; compact YAML form MAY опускать
только безопасные presentation defaults. Решение может supply только явно
объявленный launch/configuration/step input и MUST NOT добавлять stage, route,
capability, effect или правомочие.

#### Scenario: Большой package раскладывает решения по файлам
- **WHEN** author помещает допустимые YAML decision declarations в разрешённое
  дерево package
- **THEN** compiler читает их как один catalog, а пути улучшают навигацию, но
  не меняют graph или semantic meaning

#### Scenario: Решение пытается включить optional feature
- **WHEN** catalog answer прямо изменяет feature, route или capability, не
  будучи declared configuration input с обычной validation
- **THEN** compiler отказывает до sealing

### Requirement: Условный вопрос зависит только от sealed предшественника
Project YAML MAY ограничить видимость решения выбранным package profile и
exact typed answer previously declared preflight decision. Compiler MUST
reject unknown, forward or cyclic predecessor references before sealing. Such
a predicate MUST NOT add a route, stage, effect, capability or permission.

#### Scenario: Roadmap milestone появляется после linkage
- **WHEN** `roadmap_milestone` declares exact predecessor answer
  `roadmap_linkage = "link"`
- **THEN** host presents it only after that answer and records both values in
  the same immutable Decision Sheet

### Requirement: Project default не маскирует выбор запуска
Project configuration MUST различать reviewed package default и explicit
per-Run launch value. Default MAY заполнить omitted optional launch choice
только по rule sealed package, но host/CLI selection для одного Run MUST иметь
приоритет без записи обратно в tracked authoring files.

#### Scenario: Interactive host выбирает другой profile
- **WHEN** host получает omitted package profile и пользователь выбирает
  допустимый не-default profile
- **THEN** новый Run использует выбор пользователя, а `extend.yaml` остаётся
  byte-for-byte прежним

#### Scenario: Программа проекта для вставного шага
- **WHEN** `extend.yaml` содержит `execution_bindings.steps.<short name>` для
  шага, который вставляет одно из его `extensions`, и этот шаг объявляет
  `operation: process`
- **THEN** компиляция запечатывает привязку вместе с пакетными (та же форма,
  тот же `--allow-executable` и `--allow-execution`); привязка для шага,
  который ни одно расширение не вставляет, и шаг, привязанный и пакетом, и
  проектом — отказ

#### Scenario: Постоянные ответы проекта на объявленные решения
- **WHEN** `extend.yaml` содержит `answers` с `decision_policy`, `preflight`
  и/или `runtime`, и запуск не называет соответствующий флаг
- **THEN** `project questionnaire` и `project start` применяют эти ответы как
  `project_default`, проверяют их по каталогу решений так же, как флаги
  (неизвестное решение, чужая фаза или неверное значение — отказ, называющий
  `extend.yaml answers.<phase>`), а названный флаг перебивает только тот
  ответ, который называет, без записи обратно в `extend.yaml`

### Requirement: Workflow repository содержит discoverable Project workflow folders
Workflow repository — любой Git-репозиторий, доступный пользователю, который
содержит одну или несколько Project workflow folders. Pri-Fly MUST находить
такие папки только по root `workflow.yaml` с marker
`authoring: prifly-project-workflow/1`, не спускаясь внутрь найденной папки,
не следуя symlinks и с ограниченной глубиной обхода. Repository MUST NOT
требовать отдельный manifest или registration file: `examples/` самого
Pri-Fly является таким repository без изменений. Если найдена ровно одна
папка, установка MAY обойтись без явного пути; при нескольких папках без
явного `--path` и при отсутствии папок команда MUST отказать с перечнем
найденных путей и без записи в repository проекта. Явный `--path` MUST
указывать на папку с marker; иначе — отказ.

#### Scenario: Repository содержит один сценарий
- **WHEN** пользователь устанавливает repository, в котором найдена одна
  Project workflow folder
- **THEN** именно она копируется без дополнительного выбора

#### Scenario: Repository содержит несколько сценариев
- **WHEN** пользователь устанавливает repository с несколькими папками и не
  задал `--path`
- **THEN** Pri-Fly отказывает, перечисляет найденные пути и не меняет
  `.prifly/`

#### Scenario: Путь указывает на папку без marker
- **WHEN** `--path` называет каталог, чей `workflow.yaml` отсутствует или не
  имеет marker `prifly-project-workflow/1`
- **THEN** установка отказывает до копирования и регистрации

### Requirement: Установка workflow folder разделяет obtain, validate и register
`prifly project workflows add` MUST получить exact commit по запрошенному ref
(tag, branch или commit; по умолчанию remote HEAD), скопировать из выбранной
папки только regular files и структурно проверить копию тем же reader
Project workflow folder, что использует compile, прежде чем атомарно
поместить её в `.prifly/workflows/NAME/` и объявить `packages.NAME` и
`launches.NAME` в tracked `project.yaml`. Symlink, вложенный Git repository
или gitlink, превышение лимитов количества и размера файлов MUST быть
отказом без частичной папки. Имя берётся из `--name` или basename папки и
MUST удовлетворять правилам launch ID; занятое имя папки, package или launch
и другой declared package с тем же `package.id` MUST быть отказом. Установка
MUST NOT seal-ить, импортировать или доверять package, компилировать его
против host, создавать Run или Git commit; ни один полученный файл не
исполняется. Результат MUST называть identity package, declared external
references и записанный origin, а также оставшиеся шаги владельца: review,
commit `.prifly` и обычный `project compile`.

#### Scenario: Сценарий установлен из репозитория
- **WHEN** пользователь выполняет `add` с валидным repository и ref
- **THEN** появляется `.prifly/workflows/NAME/` с declared package и launch, а
  authority, sealed packages и Runs не меняются

#### Scenario: Имя уже занято
- **WHEN** `.prifly/workflows/NAME`, `packages.NAME` или `launches.NAME` уже
  существуют
- **THEN** установка отказывает и не перезаписывает существующую папку или
  запись

#### Scenario: Папка содержит symlink
- **WHEN** выбранная папка в repository содержит symlink или вложенный Git
  repository
- **THEN** установка отказывает до записи в `.prifly/`

### Requirement: Workflow folder origin закрепляет exact commit и digest
Для установленной папки tracked `project.yaml` MUST хранить
`packages.NAME.origin` со строгими полями: `repository` без userinfo, `path`
внутри repository, `ref`, `commit` из 40 hex, `digest` дерева папки без
корневого `extend.yaml`, необязательные `extend_digest` для upstream
`extend.yaml` и `catalog` для установки по имени каталога. Origin — заявление
установившей команды, проверяемое локальным digest; это не TrustDecision и не
sealed `PackageOrigin`. Profile без `origin` остаётся допустимым
`prifly-project-profile/2`; неизвестное поле или невалидное значение внутри
`origin` MUST быть отказом чтения профиля. Написанная вручную папка без
origin не подлежит `update`.

#### Scenario: Профиль без origin читается как прежде
- **WHEN** `project.yaml` объявляет package только с `source`
- **THEN** `project workflows`, `compile` и `start` работают без изменений

#### Scenario: Origin содержит неизвестное поле
- **WHEN** `packages.NAME.origin` содержит поле вне закрытого списка или
  `commit` не из 40 hex
- **THEN** чтение профиля отказывает с понятной diagnostic

### Requirement: Update сохраняет exact identity и правки команды
`project workflows update NAME` MUST требовать origin, пересчитать digest
folder без `extend.yaml` и без поддерева `project/` (файлы команды) и при
расхождении отказать с изменёнными paths без перезаписи. Неизменный remote
commit при совпадающем digest MUST давать read-only успех. Иначе команда MUST
получить новую folder по тому же path, проверить её как при add, перенести
локальный `extend.yaml` и поддерево `project/` byte-for-byte (upstream с
папкой `project/` — отказ), атомарно заменить folder и origin. Компилятор MUST
читать компоненты и из `project/<kind>/`. Результат MUST сообщать изменение upstream `extend.yaml` и
сохранение авторской `package.version`. Sealed packages, locks, Runs и evidence
MUST NOT меняться. В `/3` новые source bytes при прежней авторской версии MUST
давать новую exact сборку. `/2` сохраняет legacy identity conflict и явное
сообщение о необходимости миграции для вариантов. Подмена bytes уже sealed
identity MUST оставаться отказом в обоих путях, а не тихой заменой.

#### Scenario: Папка изменена локально
- **WHEN** digest folder без `extend.yaml` отличается от origin
- **THEN** update перечисляет изменённые paths и ничего не переписывает

#### Scenario: Удалённый commit не изменился
- **WHEN** ref указывает на тот же commit, а digest совпадает
- **THEN** update сообщает актуальность и ничего не записывает

#### Scenario: Upstream не поднял версию package
- **WHEN** новая folder отличается bytes, но авторская `package.version` та же
- **THEN** update явно сообщает этот факт; `/3` создаст другую exact сборку,
  а `/2` предупреждает о конфликте при существующей sealed identity

### Requirement: Remove убирает folder из tracked profile, а не из authority
`prifly project workflows remove NAME` MUST удалить `.prifly/workflows/NAME`,
запись `packages.NAME` и каждый launch, чей `workflow` лежит в этой папке.
Команда MUST NOT изменять sealed packages, Runs, receipts или evidence в
authority: их история сохраняется по общим правилам uninstall.

#### Scenario: Установленный сценарий удалён
- **WHEN** пользователь выполняет `remove` для объявленного package
- **THEN** папка и её launches исчезают из tracked profile, а authority
  остаётся прежней

### Requirement: Workflow catalog служит только discovery
Workflow catalog — Git-репозиторий с root `catalog.yaml`
`prifly-workflow-catalog/1`: карта `categories` и карта `workflows`, где
каждая запись называет `title`, `description`, `category`, `repository`,
`path`, необязательные `ref`, `commit` и `tags`. Имена записей и категорий
MUST следовать правилам launch ID; неизвестное поле, неизвестная категория,
относительный `repository` или превышение лимитов MUST быть отказом.
`search` MUST возвращать детерминированный список с категориями и
фильтровать по подстроке и категории. `add NAME` MUST разрешить запись
каталога и далее следовать обычной установке из repository; если запись
объявляет `commit`, полученный commit MUST совпасть, иначе — отказ. Каталог
MUST NOT переносить bytes сценариев, ключи или trust; его чтение не делает
запись доверенной.

#### Scenario: Поиск по каталогу
- **WHEN** пользователь выполняет `search` с подстрокой или категорией
- **THEN** он получает отфильтрованный детерминированный список записей без
  изменения repository проекта

#### Scenario: Закреплённый commit не совпал
- **WHEN** запись каталога объявляет `commit`, а repository по `ref` даёт
  другой commit
- **THEN** установка отказывает до копирования

#### Scenario: Запись каталога неизвестна
- **WHEN** `add NAME` не находит запись в выбранном каталоге
- **THEN** команда отказывает и не пытается угадать repository

### Requirement: Репозиторий Pri-Fly не поставляет product workflows
`examples/` репозитория Pri-Fly MUST содержать только authoring references и
нейтральные примеры контракта; product workflow packages, включая AI Factory,
MUST жить во внешних Workflow repositories и попадать в проект через Workflow
catalog или `project workflows add`. Engine-гарантии — declared Workspace tree
bindings, package profiles, decision catalog, `exclude` и `settings` — MUST
проверяться нейтральными fixtures Pri-Fly, а контракт конкретного product
package — проверками его собственного repository против latest stable release
Pri-Fly. Изменение YAML authoring contract Pri-Fly MUST NOT считаться
совместимым с внешним package молча: его repository проверяет совместимость
сам и поднимает свою версию.

#### Scenario: Проекту нужен product workflow
- **WHEN** разработчик хочет сценарий AI Factory
- **THEN** он устанавливает его из каталога или repository, а в `examples/`
  Pri-Fly такой папки нет

#### Scenario: Engine feature меняется
- **WHEN** Pri-Fly меняет compile, profiles или decision catalog
- **THEN** регрессия ловится нейтральным fixture Pri-Fly, а внешний repository
  проверяет свой package против released Pri-Fly отдельно

### Requirement: Assisted шаг объявляет время работы отдельно от ожидания решения
Новый versioned authoring и StepDefinition MUST позволять автору задать
конечный положительный срок активной assisted доставки и отдельно срок одного
объявленного ожидания человека. В новом контракте отсутствие настройки
ожидания MUST означать отсутствие календарного срока; активный срок MUST
иметь явный документированный конечный default. Предпросмотр MUST показывать
оба значения и их источник до запуска. Настройки MUST закрепляться вместе
с definition; изменение YAML не меняет уже созданный Run.

Compiler MUST отвергать нулевой/отрицательный рабочий срок, переполнение,
неподдержанный contract и применение assisted настроек к несовместимому
executor. Legacy authoring MUST сохранять прежнюю compilation и сроки;
переход на новый contract MUST быть явным и видимым в новой revision.
Нормативный source set — `openspec/specs/workflow-and-context/`.

#### Scenario: Автор не ограничил ожидание человека
- **WHEN** шаг объявлен в новом контракте без настройки срока ожидания
- **THEN** compilation закрепляет бессрочное ожидание отдельно от конечного
  рабочего срока, а preview объясняет эту разницу

#### Scenario: Автор задаёт другой рабочий срок
- **WHEN** два шага нового контракта имеют разные допустимые active limits
- **THEN** каждый использует свой закреплённый предел без общего скрытого часа

#### Scenario: После запуска изменены настройки
- **WHEN** YAML получает новые значения сроков
- **THEN** только новая revision использует их, а ранее созданный Run не меняется

### Requirement: Узел объявляет исход каждого вердикта, который шаг может вернуть
Запечатывание MUST отвергать шаговый узел, у которого объявлен маршрут не для
каждого вердикта, достижимого для этого шага, если автор явно не объявил, что
вердикт на этом узле невозможен. Отказ MUST называть узел, вердикт и действие,
которым это исправляется.

Требование MUST относиться только к той версии контракта ревизии, которая
вводит явное объявление невозможности, и MUST NOT применяться к ревизиям,
запечатанным раньше: у них нет способа объявить невозможность, а их байты
перекомпилируются при каждой загрузке Run. Само объявление MUST быть допустимо
только в этой версии, чтобы сборка, которая его не знает, отказывала по версии
контракта, а не по неизвестному полю.

Отсутствие объявления MUST NOT толковаться как «вердикт невозможен»: разница
между решением автора и его невнимательностью MUST быть видна в самом
объявлении. Принятие отчёта с вердиктом, для которого маршрут не объявлен, и
последующий отказ при маршрутизации MUST NOT быть нормальным путём для новой
ревизии; для ранее запечатанной он остаётся прежним поведением, и принятый
отчёт MUST сохраняться.

Когда документ достиг этой версии **вставкой проекта**, а не авторством, полнота
MUST требоваться только от узлов, которые сами несут объявление невозможности.
Узлы, пришедшие из пакета, MUST судиться так, как судились бы под своей
ревизией. Проект MUST NOT получать возможность объявлять невозможность вердикта
на узле, которого он не писал: такое объявление — утверждение о чужом шаге.
Запечатывание в этом случае MUST предупреждать, называя узлы пакета с
незакрытыми вердиктами и того, кто может их закрыть.

#### Scenario: Автор не объявил отрицательный исход
- **WHEN** узел ревизии этой версии объявляет только успешный маршрут, а шаг
  способен вернуть вердикт, требующий доработки
- **THEN** запечатывание отказывает и называет недостающий вердикт, вместо того
  чтобы принять отчёт и уронить прогон на маршрутизации

#### Scenario: Автор решил, что вердикт невозможен
- **WHEN** он объявляет это явно для конкретного узла
- **THEN** запечатывание проходит, и объявление остаётся читаемым в YAML без
  обращения к коду

#### Scenario: Прогон, запечатанный прежней версией контракта
- **WHEN** сборка загружает Run, чей граф оставляет вердикт без маршрута и не
  несёт объявления невозможности
- **THEN** граф компилируется по прежнему правилу и прогон продолжается; такой
  вердикт, если он случится, остаётся ошибкой маршрутизации в рантайме, а
  принятый до неё отчёт не теряется

#### Scenario: Проект расширяет пакет прежней ревизии
- **WHEN** `extend.yaml` объявляет невозможные вердикты на вставляемом узле, из-за
  чего документ поднимается до этой версии, а узлы пакета невозможность не
  объявляют
- **THEN** запечатывание проходит, полнота проверяется только на вставленном узле,
  а незакрытые вердикты узлов пакета называются предупреждением с указанием, что
  закрыть их может только автор пакета

#### Scenario: Автор пакета сам пишет под этой ревизией
- **WHEN** документ достиг этой версии авторством, а не вставкой, и один из его
  узлов оставляет вердикт без маршрута и без объявления
- **THEN** запечатывание отказывает, как и прежде: сужение MUST NOT
  распространяться на документ, чей автор принял эту ревизию на себя

### Requirement: Package adapter явно ограничивает AIF runtime bridge
`aif-classic` MUST place its package-owned adapter before the exact pinned
upstream skill as primary and supporting instruction contexts. Adapter MAY map
only an inventoried upstream question to one declared runtime decision; all
other native dialogs MUST remain ordinary attended interaction. Its Commit Plan
grouping mapping MUST use declared `commit_grouping`; generated commit text and
push MUST NOT be presented as generic Pri-Fly decisions.

#### Scenario: Commit Plan grouping ждёт тот же Attempt
- **WHEN** pinned `aif-commit` reaches its Commit Plan grouping question
- **THEN** adapter emits the universal declared request, and its typed answer
  reaches only the redelivered same Attempt

### Requirement: Workflow объявляет checkpoint и стадии, которые его сообщают
WorkflowRevision 7 SHALL позволять workflow объявить схему checkpoint —
авторского описания точки, с которой работу можно продолжить, — и для
step-стадий назвать выходной порт, который сообщает checkpoint. Компилятор
MUST отказывать, если порт не объявлен шагом, его схема не совпадает со
схемой checkpoint workflow, стадия не является step-стадией либо стадия
называет checkpoint в workflow без объявленной схемы. Вызываемый workflow,
объявивший checkpoint, MUST иметь ту же схему, что и вызывающий, иначе
компиляция отказывает. Обязательность checkpoint для вердиктов задаёт
`required_for` порта; Core не добавляет её сам. Содержимое checkpoint Core
MUST NOT интерпретировать.

#### Scenario: Шаг сообщает checkpoint и при отказе
- **WHEN** workflow объявляет схему checkpoint, а стадия `build` называет им
  выход `state`, обязательный для `pass`, `fail` и `blocked`
- **THEN** компилятор запечатывает объявление, и шаг, вернувший любой из этих
  вердиктов без `state`, отказывается при приёме результата

#### Scenario: Схема порта не совпадает
- **WHEN** стадия называет checkpoint порт с другой схемой
- **THEN** компиляция отказывает с указателем на стадию и порт

#### Scenario: Вызываемый workflow с другой схемой
- **WHEN** вызываемый workflow объявляет checkpoint другой схемы
- **THEN** компиляция вызывающего workflow отказывает с названием вызова

### Requirement: Workflow объявляет, от чего он продолжает работу
WorkflowRevision 7 SHALL позволять workflow объявить продолжение: непустой
список идентификаторов исходных workflow, список исходов исходного Run, при
которых продолжение допустимо, и/или `from_cancelled: true` для отменённых
Runs (у них нет исхода, поэтому это отдельное объявление, а не исход), — хотя
бы одно из двух, — и для входов, заполняемых из
исходного Run, ровно один источник каждому: вход исходного Run по имени
порта, принятый выход стадии корневого вызова по имени стадии, порта и
принятому вердикту шага или исходу вызова, либо последний принятый
checkpoint. Исход `failed` без outcome MUST NOT входить в список: это случай
восстановления. Входы без источника заполняет launch обычным образом.
Компилятор MUST отказывать на несуществующий вход, повтор входа, пустой
список, неизвестный вердикт или исход и на объявление в явной ревизии ниже
7. Ревизии 1–6 MUST компилироваться как прежде.

#### Scenario: Workflow продолжения объявляет свои источники
- **WHEN** workflow ревизии 7 объявляет продолжение от workflow `X` при
  исходах `partial` и `rejected`, берёт `task` из входа исходного Run,
  `handoff` из выхода `handoff` стадии `prepare`, принятой с вердиктом `pass`,
  и `resume_from` из последнего checkpoint
- **THEN** компилятор запечатывает объявление в WorkflowRevision, и оно
  входит в digest workflow

#### Scenario: Продолжение отменённых Runs
- **WHEN** объявление продолжения содержит только `from_cancelled: true`
- **THEN** компилятор принимает его; объявление без исходов и без
  `from_cancelled` отказывается

#### Scenario: Источник назначен несуществующему входу
- **WHEN** объявление продолжения называет вход, которого у workflow нет
- **THEN** компиляция отказывает с указателем на это место объявления

#### Scenario: Объявление в старой ревизии
- **WHEN** источник ревизии 6 содержит объявление продолжения или checkpoint
- **THEN** лестница авторинга поднимает ревизию до 7, а явно указанная
  ревизия 6 отказывает с названием поля

### Requirement: Программный шаг обещает выход на вердикте blocked
Программный шаг SHALL мочь объявить выход с `blocked` в `required_for` так же,
как ассистируемый. Для этого SHALL существовать контракт шага программной
линии, в котором `blocked` допустим в `required_for`, а исполнитель остаётся
локальным процессом; опубликованные контракты шага MUST NOT меняться.
Лестница авторинга MUST выводить этот контракт для `prifly-step/1`, когда
выход обещан на `blocked`, и MUST NOT отказывать в таком объявлении. Принятый
`blocked` без обещанного выхода MUST отказываться при приёме результата, как
для ассистируемого шага.

#### Scenario: Программный шаг сообщает препятствие артефактом
- **WHEN** программный шаг объявляет выход `report`, обязательный для
  `blocked`, и возвращает `blocked` с этим выходом
- **THEN** результат принимается, выход запечатывается и доступен стадии, к
  которой ведёт `on.blocked`

#### Scenario: Обещанный выход не сообщён
- **WHEN** тот же шаг возвращает `blocked` без `report`
- **THEN** результат отказывается `output_required_missing`

#### Scenario: Ребро blocked требует обещания
- **WHEN** стадия, к которой ведёт `on.blocked`, связывает обязательный вход с
  выходом программного шага, не обещанным на `blocked`
- **THEN** компиляция отказывает `unavailable_output`, как и прежде

### Requirement: Workflow объявляет, что его Run можно возобновить
WorkflowRevision 8 SHALL позволять workflow объявить `resumable`: список
исходов, при которых его Run можно возобновить тем же workflow, и/или
`from_cancelled: true` для отменённых Runs — хотя бы одно из двух.
Объявление MUST NOT содержать маппинг входов: возобновлённый Run получает
входы исходного Run. Технический отказ без исхода восстанавливается без
объявления, как прежде. Объявление в явной ревизии ниже 8 MUST отказываться;
лестница авторинга MUST выводить ревизию 8 по наличию поля. Ревизии 1–7 MUST
компилироваться как прежде.

#### Scenario: Workflow объявляет возобновление
- **WHEN** workflow объявляет `resumable: {from_outcomes: [partial, rejected], from_cancelled: true}`
- **THEN** компилятор запечатывает объявление в WorkflowRevision 8, и оно
  входит в digest workflow

#### Scenario: Пустое объявление
- **WHEN** `resumable` не называет ни исходов, ни `from_cancelled`
- **THEN** компиляция отказывает

### Requirement: YAML автор внешней записи сохраняет границу шага

`prifly-step/2` MUST принимать `external_write` и опускать его вместе с
`effects.class: external_write` в StepDefinition v11. Явный pin более ранней
версии MUST быть отказан; `prifly-step/1` MUST не принимать поле. Отсутствие
поля MUST оставлять прежние lowered bytes неизменными.

#### Scenario: Автор объявил внешнюю запись
- **WHEN** assisted YAML step объявляет систему, изменяющие операции и цель
- **THEN** compiled StepDefinition v11 несёт ту же границу без её интерпретации

#### Scenario: Старый authoring marker
- **WHEN** `prifly-step/1` содержит `external_write`
- **THEN** compile отказывает до Run, не удаляя поле молча

### Requirement: Устаревшие редакции package выводятся из доверенного разрешения без потери истории

При установке новой exact compiled edition того же package Pri-Fly SHALL переводить в существующий `PackageStatus=Removed` только минимальное число более старых trusted editions, необходимое для соблюдения бюджета Registry. Кандидат MUST не быть выбранной новой редакцией, единственной предыдущей доступной редакцией, dependency другого установленного package или редакцией, которую держит незавершённый Run. Порядок редакций MUST определяться подтверждённым временем импорта и exact identity, а не лексической сортировкой compiled version. При недостатке безопасных кандидатов установка MUST отказать без изменения прежнего доверия.

Автоматическое изменение статуса MUST сохранять sealed bytes, запись package lifecycle, pinned definitions и evidence исторических Runs. Оно не является security revocation, удалением Run или очисткой диска. Явный `package remove`/`restore` остаётся отдельным действием владельца.

#### Scenario: Несколько старых сборок занимают лимит
- **WHEN** новая сборка не помещается в Registry и две более старые редакции того же package не имеют держателей или зависимых packages
- **THEN** минимально достаточное число старых редакций получает `Removed`, а новая сборка устанавливается с сохранением одной предыдущей доступной редакции

#### Scenario: Старый Run ещё использует редакцию
- **WHEN** единственную подходящую старую редакцию удерживает незавершённый Run
- **THEN** Pri-Fly не выводит её из доверия и отказывает в установке с указанием ограничивающей причины

#### Scenario: Историческая проверка после вывода редакции
- **WHEN** terminal Run, исполнявшийся на автоматически удалённой из разрешения редакции, открывают позже
- **THEN** его pinned definitions и evidence читаются без переписывания, а статус package остаётся аудируемым

### Requirement: Ассистируемый шаг явно запрашивает Git Workspace только для чтения

Ассистируемый step MAY объявить `repository_workspace: read_only` независимо от `effects.class`. Эта декларация MUST требовать выбранный Git Workspace для Run и MUST опускаться из `prifly-step/2` в отдельный StepDefinition v13 без изменения старых definitions. Она MUST NOT разрешать изменение дерева. Программный step, старый authoring marker и более ранние StepDefinition MUST отказывать новому полю. Шаг без такой декларации MUST NOT получать claim только потому, что объявил внешний эффект.

#### Scenario: Внешний эффект и чтение репозитория независимы
- **WHEN** ассистируемый step объявляет `external_write` и `repository_workspace: read_only`
- **THEN** ему нужен Git Workspace для чтения, а разрешённая внешняя операция остаётся ограниченной отдельной границей

#### Scenario: Внешняя задача без Git
- **WHEN** ассистируемый step объявляет внешнюю запись без `repository_workspace`
- **THEN** Project launch не требует Git Workspace из-за одного только внешнего эффекта

#### Scenario: Исторический контракт не расширен
- **WHEN** новое поле подано под старым marker или StepDefinition до v13
- **THEN** compile отказывает до Run, не дописывая поле в старую форму

### Requirement: Call extension имеет явную authoring revision и discriminated форму
Новая форма `extend.yaml` SHALL объявлять `authoring: prifly-extension/2`.
Каждая запись `extensions` MUST содержать ровно одно из `step` или `call`,
непустые `id`, `workflow`, `between` и `on`. Отсутствие обеих ветвей или
одновременное указание MUST быть named compile refusal. В call ветви `call`
SHALL быть short name из ID объявленного local WorkflowRevision, а extension
`id` SHALL именовать вставленную root stage независимо от target. Stage ID
collision MUST отказываться, не заменяя существующую stage.

Call SHALL принимать optional `input_bindings` с нулём или несколькими
элементами в пределах обычного call contract и optional `on_error`, адресующий
существующую root stage. Binding expression SHALL иметь форму
`$stages.STAGE.PORT`, доступную в scope root graph. `impossible_verdicts` MUST
быть разрешён только в step ветви. `on` у call MUST проверяться по exact
`allowed_outcomes` callee, не по StepResult verdicts; каждый разрешённый callee
outcome MUST иметь маршрут. Имена вне допустимого набора MUST отказываться.

Немаркированный legacy `extend.yaml` MUST сохранять step-only contract, прежние
defaults, stage IDs, ограничения и sealed/build bytes неизменных входов. Call
без нового marker и неизвестный marker MUST отказываться до sealing. Новый
editor contract SHALL публиковаться отдельно от сохранённого `extension-v1`,
поддерживать explicit version selection и однозначную automatic mapping.
Новый call path SHALL требовать Project profile `/3`; `/2` MUST сохранять
прежний смысл без автоматической миграции.

#### Scenario: Трёхвходовая вставка объявлена явно
- **WHEN** marker `/2` и Project profile `/3` задают `call: project-quality`, три stage-output bindings и все разрешённые outcomes
- **THEN** compiler создаёт native call stage с ID extension `id`, не создавая новые request/schema/finish stages по именам

#### Scenario: Legacy step не мигрирует автоматически
- **WHEN** прежняя немаркированная step fixture компилируется новым CLI без изменения входов
- **THEN** сохраняются stage ID, binding limit, verdict semantics и прежние sealed refs / b1 vectors

#### Scenario: Ветви смешаны или новая форма не выбрана
- **WHEN** запись содержит step и call, ни одной ветви, call с `impossible_verdicts`, call без marker либо call в profile `/2`
- **THEN** компиляция возвращает named refusal без запуска или неявного обновления profile

### Requirement: Call extension разрешает только объявленный exact local callee
Call target SHALL разрешаться среди workflow components одной выбранной folder,
включая `workflows/` и `project/workflows/`, по short name из authored ID.
Resolver MUST получить ровно один WorkflowRevision, проверить kind и запечатать
его exact compiled `id`, `version`, `digest` вместе со всем исполняемым closure.
Все owned refs SHALL связываться с compiled identities по обычным правилам
Project `/3`, а external refs внутри closure SHALL оставаться exact.

Unknown target, wrong-kind target, неоднозначный short name/identity,
несогласованный digest, отсутствующая dependency или call/repeat cycle MUST
давать named refusal до Run admission. Результат MUST NOT зависеть от порядка
YAML filenames или наличия «последней установленной» package edition.
Установленный package или sibling folder MUST NOT становиться целью поиска
необъявленно. Явно вендоренный child bundle SHALL быть достаточным; automatic
cross-package import не требуется.

#### Scenario: Переименование файлов не выбирает другую revision
- **WHEN** declared local child с тем же authored content расположен раньше или позже parent в порядке чтения файлов
- **THEN** компиляция разрешает тот же exact callee и closure; filename не выбирает версию или stage

#### Scenario: Resolver не может доказать единственную цель
- **WHEN** target отсутствует, существует только как step/schema, неоднозначен либо создаёт цикл
- **THEN** public compile отказывает с named diagnostic и не выбирает произвольную цель из registry

### Requirement: Call extension сохраняет typed inputs и гарантии outputs по outcome
Call extension SHALL проходить ordinary native call проверку declared ports,
required inputs, producer reachability и exact schema refs. Compiler MUST
отвергать неизвестный input/output, поздний или недостижимый producer,
незаполненный обязательный input и несовпадающий schema ref, даже когда JSON
shape похож. Existing configuration scope/default rules SHALL сохраняться:
порт с именем `configuration` не становится project-scoped без такого объявления.
Bindings MUST NOT обходить запрет override project-scoped configuration.

Downstream root stages SHALL иметь доступ к declared exports через
`$stages.<extension-id>.<port>` по обычной guaranteed-output проверке каждого
достижимого outcome. Приватные child stages MUST NOT становиться root producers.
Отсутствующий export MUST оставаться отсутствующим; error/cancel path MUST NOT
получать придуманные outputs или defaults вставки.

#### Scenario: Review и UI/UX contracts используют обычные порты
- **WHEN** один child объявляет input `request` и outputs `report/gate`, а другой — inputs `configuration/ui/ux` и outputs `gate/ui_report/ux_report/environment/release`
- **THEN** оба компилируются с exact declared schemas и передают downstream только exports, гарантированные на выбранном outcome; Core не назначает этим именам продуктовую policy

#### Scenario: Partial route читает только success output
- **WHEN** child гарантирует output только на `succeeded`, а downstream после `partial` требует его
- **THEN** компиляция отказывает по ordinary unavailable-output rule; placeholder и пустой success artifact не создаются

### Requirement: Вставленный call исполняется как обычное native включение
Вставленный call SHALL создавать WorkflowInvocation внутри того же Run, с теми
же claim/candidate контекстом и ordinary policy. Он MUST NOT запускать
`project start` через program/assisted step, независимый Run или скрытый bridge.
Declared child outcomes SHALL маршрутизироваться по `on`; child failure SHALL
следовать native `on_error` при его наличии, а cancellation SHALL сохранять
native waiting/settlement semantics. Partial/blocked assessment MUST NOT
превращаться в успех неявно; явный авторский route SHALL проверяться обычным
контрактом callee и parent без product-specific policy Core.

Whole closure SHALL сохранять effect/trust ceilings, child-depth, step,
transition, storage и resource limits, включая descendant calls. Resource,
объявленный для root call stage, SHALL действовать на его descendant Attempts
по existing resource contract. Native cancel MUST NOT объявляться доказательством
остановки внешнего actor. Continue/recover SHALL применять existing effective
accepted-prefix rules: replay root call выполняет весь child заново, а reuse
его accepted exports требует совместимого полного контракта subtree.

#### Scenario: Исходы и технический сбой различимы
- **WHEN** child заканчивается каждым из своих declared outcomes, технически отказывает либо отменяется
- **THEN** parent следует authored outcome/error route либо остаётся waiting по native cancel semantics, и его read state сохраняет child identity и причину

#### Scenario: Policy не допускает глубину или effect
- **WHEN** вставленный child или его descendant требует превышения current policy, ресурса либо бюджета
- **THEN** штатный admission/compile refusal предотвращает недопущенную работу без повышения limits вставкой

#### Scenario: Принятый child изменился перед продолжением
- **WHEN** effective accepted prefix включает child, чей contract/bindings/routes изменены новым package
- **THEN** продолжение отказывает с named причиной либо оператор выбирает допустимую более раннюю root replay point; stale exports не переиспользуются и source Run остаётся неизменным

### Requirement: Project явно связывает программы owned child steps без правки upstream
В marked extension `/2` `execution_bindings.steps` SHALL разрешать существующую
форму binding по short name не только вставленного step, но и объявленного
owned program step, достижимого в closure вставленного call. Legacy unmarked
scope MUST оставаться прежним. Неоднозначный short name, target вне такого
closure, wrong-kind или попытка заменить existing package program binding MUST
отказываться. Само имя callee MUST NOT генерировать executable или binding.

Программы и supporting files SHALL seal-иться и проверяться по existing
execution contract, с ordinary local allowlist и explicit execution consent.
Call stage MUST NOT получать program binding вместо leaf step. Поле MUST NOT
становиться способом заменить команды произвольных upstream/sibling stages.

#### Scenario: Child program доставлен явно
- **WHEN** проект объявляет local child program step и его execution binding в marked extend, а root source не меняется
- **THEN** compilation запечатывает точные program/supporting bytes для этого leaf step; start требует ordinary execution consent и исполняет его внутри native child

#### Scenario: Binding пытается изменить чужую программу
- **WHEN** binding адресует несвязанный sibling step, неоднозначное имя либо уже связанную upstream program definition
- **THEN** compilation отказывает до исполнения, не заменяя package program

### Requirement: Project объявляет общий шаблон имени disposable worktree

Tracked Project execution profile `/4` SHALL поддерживать optional общий блок `worktree_naming` с `template` и `bindings`. Он применяется только при создании нового `worktree` claim. Профиль без блока SHALL сохранять прежние имена; `/2` и `/3` MUST NOT принимать новый блок или автоматически мигрировать. `/4` SHALL наследовать остальные возможности `/3`, включая command-only запуск без Git и host, queue и step/call extensions.

Template SHALL задавать один basename с placeholders `{name}`; каталог SHALL находиться непосредственно под authority ClaimRoot, ветка SHALL использовать фиксированный prefix `prifly/`. Отдельный root, произвольный ref template, shell expression, environment interpolation и трактовка текста задачи как программы MUST NOT поддерживаться.

Каждый использованный placeholder MUST иметь ровно одну явную binding: строковую `value` либо объявленный `input` выбранного launch с JSON `pointer`. Pointer SHALL использовать RFC 6901, включая пустую строку для всего JSON value. Источник MUST давать строку; missing, null, числа, массивы, объекты, неизвестные inputs и placeholders SHALL отклоняться до claim creation. Неиспользованные bindings и неизвестные поля SHALL отклоняться. Task source/ID SHALL передаваться объявленными входами, без неявного чтения queue metadata, tracker lookup или извлечения номера из brief.

Значения SHALL проходить строгую проверку безопасных компонентов без silent slugification или усечения. Итоговый basename и каждый suffix candidate MUST быть допустимыми компонентом пути и Git branch ref; нарушения SHALL давать предметную диагностику до worktree effects. Для `checkout`, запуска без Workspace и передачи существующего claim runtime MUST NOT требовать task naming inputs, отсутствующие у выбранного launch; структурная корректность профиля всё равно SHALL проверяться.

Текущий authoritative source set — `openspec/specs/workflow-and-context/spec.md`; ownership не переносится. Новый профиль и schema публикуются отдельно от существующих форм.

#### Scenario: Проект передаёт источник и номер задачи явно
- **WHEN** template равен `{project_name}-{task_source}-{task_id}`, bindings дают `smsplace`, `trucker`, `default-123` из константы и объявленного JSON input
- **THEN** основа каталога равна `smsplace-trucker-default-123`, основа ветки — `prifly/smsplace-trucker-default-123`

#### Scenario: Значение не подходит для имени
- **WHEN** binding отсутствует, даёт null или содержит `../other`, slash, backslash либо Git ref control syntax
- **THEN** prepare/start возвращает named refusal с binding/port/pointer без создания claim или дерева

#### Scenario: Launch не создаёт новое дерево
- **WHEN** выбран command-only launch, `checkout` или продолжение с передачей существующего claim
- **THEN** именование нового дерева не вычисляется, а shared блок не добавляет этому launch фиктивные inputs или Git requirement

#### Scenario: Старый профиль содержит новый блок
- **WHEN** профиль `/2` или `/3` объявляет `worktree_naming`
- **THEN** parser отказывает и объясняет необходимость явного перехода на `/4`, сохраняя прежний контракт

### Requirement: Unified composition requires explicit root opt-in
Единая authoring форма SHALL выбираться через `prifly-extension/5` выбранного root либо root folder `prifly-project-workflow/3`. Она SHALL объединять source composition и declared extension points в одном compiler path. Каждый документ MUST проверяться своей closed schema.

Root без нового opt-in MUST сохранять прежние readers, meaning, native definitions и build identity. Наличие нового provider MUST NOT молча менять режим старого root. Existing `/4` entries внутри нового inheritance SHALL сохранять собственные local resolution и consumer rules.

Авторитетные source sets остаются в main `workflow-and-context`, `cli-protocol`, `published-contracts` и `specification-governance` по `SOURCE-OF-TRUTH.md`. Этот delta задаёт только новый opt-in. Active changes `/3` и `/4` остаются baseline прежних форм.

#### Scenario: Existing point project remains unchanged
- **WHEN** прежний root и `prifly-extension/4` компилируются binary с поддержкой `/5`
- **THEN** compiler сохраняет прежние sealed definitions, b1 identity, output versions и refusal codes без source rewrite

#### Scenario: New provider does not upgrade old root
- **WHEN** старый root импортирует source, которому нужен unified authoring
- **THEN** compiler возвращает named version refusal до effects, а не включает новый режим автоматически

### Requirement: Imported point visibility is an explicit package export
Folder `/3` SHALL добавлять `exports.points`. Каждый public point export MUST называть public workflow export и local point declaration из неизменённого sidecar `/1`. Target point MUST принадлежать declaring package и находиться в reachable closure выбранного workflow export.

Экспорт workflow MUST NOT автоматически публиковать его points или private components. Point export вложенного child либо repeat body SHALL давать право выбрать hook, а не прямой доступ к private workflow. Все прочитанные sidecar declarations MUST валидироваться в исходной owner inventory.

#### Scenario: Consumer selects a published nested point
- **WHEN** provider экспортирует hook внутри closure public workflow, а consumer явно импортирует provider и выбирает этот point export
- **THEN** compiler применяет разрешённую реализацию к scoped variant public workflow, не создавая public export private body

#### Scenario: Consumer guesses a private point name
- **WHEN** имя есть в sidecar, но отсутствует в `exports.points`
- **THEN** compiler отказывает до создания package и не ищет target в flattened inventory

### Requirement: Point selection retains positive source ownership
`/5` SHALL разрешать scalar `point` для local либо однозначного inherited point. Object `{parent, name}` SHALL выбирать visible point непосредственного parent. Object `{import, export}` SHALL выбирать public point export explicit import. Смешанные, неполные и неоднозначные selectors MUST отказываться.

Point target MUST проверяться по положительной inventory declaring owner до flattening. Local point implementation MUST сохранять project-owned scope `/4`. Qualified implementation SHALL разрешаться только через explicit component export. Source folder программы MUST NOT считаться доказательством ownership definition.

При наследовании root point compiler SHALL сохранять original owner и явно связывать target с effective derived root. Совпавший ID чужого definition MUST NOT давать права владельца.

#### Scenario: Foreign definition collides with an owned ID
- **WHEN** imported definition имеет такой же ID, как объявленный target либо program binding другого source
- **THEN** compiler проверяет owner, kind и exact variant, а неподтверждённую подмену отвергает

#### Scenario: Parent root receives a derived identity
- **WHEN** child наследует root graph и point общего ancestor
- **THEN** point адресует corresponding derived root, сохраняя original owner и неизменные source bytes ancestor

### Requirement: Point implementations preserve declared inputs routes and consumers
Point leaf `/5` SHALL содержать `id`, `point`, ровно один `step|call` и `output_bindings`. Inputs, anchors, routes и разрешённые consumers SHALL определяться только sidecar владельца.

Каждый consumer MUST иметь explicit producer output с exact compatible schema и доказанной native availability. Client routes, arbitrary consumer keys и input sources внутри point entry MUST отказываться. Missing output MUST NOT заменяться прежним carrier или считаться success.

`enabled: false` SHALL сохранять original passthrough. Disabled implementation MUST NOT расширять executable closure или execution consent. Static declaration validation SHALL сохраняться.

#### Scenario: Repair needs a fresh carrier
- **WHEN** выбранный point связывает reader, finish либо следующую iteration с output measurement
- **THEN** соответствующий consumer получает именно новый output; вложенные ArtifactRef сохраняют свою identity

#### Scenario: Implementation is disabled
- **WHEN** entry имеет enabled false
- **THEN** прежний маршрут и bindings сохраняются, а supporting program implementation не читается для исполнения

### Requirement: Unified inheritance and layers retain declaration identity
Единый путь SHALL поддерживать parents, imports и layers без изменения их source semantics. Общий ancestor SHALL применяться один раз; независимые contributions MUST NOT исчезать по совпавшим именам или bytes.

Настройки SHALL объединяться по immutable declarations и ancestry. Потомок SHALL перекрывать своего ancestor; конфликт независимых declarations SHALL требовать explicit consumer resolution. Opaque values и списки SHALL заменяться целиком.

Layer `/5` SHALL разрешать settings, imports и root/point entries. Nested layers, extends и arrange в слое MUST отказываться. Повторное explicit подключение normalized layer path MUST отказываться между любыми declarations. Inherited read общего cached ancestor MUST NOT считаться новым explicit подключением.

#### Scenario: Parents add different checks at one point
- **WHEN** два parents наследуют общую exact основу и добавляют разные active contributions одной точки
- **THEN** compiler сохраняет оба origins и требует допустимую explicit composition вместо выбора порядка parents

#### Scenario: Two parents include the same layer explicitly
- **WHEN** declarations используют разные написания одного normalized layer path
- **THEN** compiler возвращает duplicate-layer refusal до merge; общий ancestor с одной declaration остаётся допустимым

### Requirement: Point policies create isolated compiled workflow variants
Unified compiler SHALL создавать отдельные immutable compiled variants для разных effective point policies либо settings одного source workflow. Point binding import SHALL относиться к workflow export, указанному point export, в scope выбранного import alias.

Другой alias либо другой workflow export MUST сохранять собственную policy. Shared child с различающимися policies MUST получать отдельные compiled variants. Их author IDs и source bytes MUST сохраняться; compiled refs MUST различаться.

Повторные uses одной effective policy SHALL переиспользовать один exact variant. Независимые source owners MUST NOT объединяться по одному ID или hash содержимого. Variant dependencies MUST быть конечными и проходить общие compile budgets.

#### Scenario: Same provider is used with and without measurement
- **WHEN** consumer импортирует один provider двумя aliases и выбирает point только для первого workflow export
- **THEN** первая compiled closure содержит measurement, вторая сохраняет passthrough; source provider не изменяется

#### Scenario: Exported workflows share a private child
- **WHEN** два exports используют один child, а point policy меняется только для одного export
- **THEN** resealing создаёт нужные child variants и не переносит изменение во второй export

### Requirement: Point groups stay within native output and route contracts
Point arrange SHALL явно перечислять active contributions одной canonical point и одного variant. Каждый member SHALL учитываться ровно один раз. Unknown, disabled, duplicated и потерянные members MUST вызывать отказ. Inherited group SHALL сохраняться как целое contribution.

Автоматическая point group SHALL разрешаться только при пустом `consumers`. Она MUST иметь совместимый sidecar call contract `succeeded/rejected/on_error`. Success и rejection destinations MUST различаться. Step pass и Call succeeded SHALL соответствовать success route. Остальные достижимые step verdicts и declared Call outcomes SHALL соответствовать rejection route. Step on_error MUST совпадать с Call on_error; authored impossible_verdicts SHALL сохраняться. Разные failure destinations MUST NOT объединяться молча.

Sequence SHALL требовать успеха всех members в порядке автора. Parallel SHALL использовать native all/all/wait. Choice SHALL иметь explicit default и `on_unknown: rejected`. Technical failure SHALL оставаться failure без business outcome и достигать declared outer `on_error`.

Автоматическая point group с consumer ports MUST давать `project_composition_point_group_outputs_unsupported`. Такая точка SHALL принимать один Step либо typed Call с обычными native inputs/outputs. Неявный branch-output transport и dereference AggregateManifest MUST NOT добавляться.

#### Scenario: Two acceptance checks use an output-free point
- **WHEN** point имеет пустой consumers и compatible routes, а consumer явно группирует UI и audit параллельно
- **THEN** обе branches исполняются и settle до success; техническая ошибка не превращается в rejected outcome

#### Scenario: Parallel point group would supply a carrier
- **WHEN** arrange пытается автоматически объединить members точки с carrier consumers
- **THEN** compile возвращает explicit unsupported refusal до effects и требует отдельную typed Call реализацию

### Requirement: Root contributions and points have disjoint authority
Unified root entry SHALL сохранять ограничение direct route собственного effective root. Он MUST NOT адресовать internals чужого imported workflow.

Одна запись MUST выбирать root attachment либо point selector. Две независимые записи, занимающие один physical anchor либо consumer одного variant, MUST конфликтовать. Порядок файлов MUST NOT разрешать конфликт. Допустимый point arrange SHALL заменять свои members одной planned insertion.

#### Scenario: Root insertion overlaps a selected point
- **WHEN** обе записи занимают один anchor в одном compiled variant
- **THEN** compiler возвращает named conflict, не меняя порядок либо подавляя запись

### Requirement: Unified preparation preserves programs effects and bounded source reads
Programs SHALL связываться только с собственными selected definition variants. Provider program override MUST отказываться. Unselected private program MUST пропускаться до supporting file reads. Provenance SHALL сохранять каждый реально прочитанный path, даже при dedup identical binding.

Общие пределы SHALL сохранять folders 32, dependency depth 8, layers 32, group depth 8 и members 32. Point sidecar SHALL сохранять 256 declarations. Unified compile SHALL иметь общий предел 256 Workflow variants, включая generated wrappers. File/byte и native limits SHALL действовать дополнительно и не сбрасываться на import либо clone.

Compiler MUST NOT выполнять fetch, trust, programs или authority mutation. Existing effects, execution consent и root recovery frontier SHALL сохраняться. Source composition MUST NOT добавлять filesystem/process effects внутрь transform write transaction.

#### Scenario: Aliases attempt to reset a variant budget
- **WHEN** aliases и nested imports создают более 256 workflow variants либо превышают другой общий предел
- **THEN** compiler возвращает named limit refusal до effects без повышения runtime budgets

#### Scenario: Continue follows a repaired nested implementation
- **WHEN** reviewed continue повторяет root Call/Repeat frontier
- **THEN** native recovery rules остаются прежними; новая composition не создаёт nested-stage resume или stale carrier reuse

### Requirement: Project owns typed worktree naming inputs outside the workflow

Project profile `/5` SHALL разрешать `worktree_naming.inputs`: именованные JSON inputs с `schema` — относительным путём к локальной JSON Schema проекта. Схемы MUST находиться внутри `.prifly/`, вне upstream-owned файлов. Reader MUST отвергать symlinks, выход из repository и сетевые schema references. В первой редакции допускаются самодостаточные JSON Schema 2020-12 с локальными fragment references. Profile SHALL допускать не более 16 naming inputs; каждый input MUST использоваться хотя бы одним binding. Values и schemas SHALL соблюдать опубликованные ограничения размера JSON input. Полный persisted snapshot SHALL занимать не более 128 KiB (131072 bytes) canonical UTF-8 JSON, включая declaration, schemas, values, digests и остальные snapshot fields. Этот общий предел MUST проверяться независимо от размера каждого файла.

Binding SHALL содержать ровно один вариант: `value`, `input` с `pointer` либо `naming_input` с `pointer`. `input` SHALL сохранять значение входа workflow. `naming_input` SHALL адресовать только именованный input из `worktree_naming.inputs`. Одинаковые имена в этих пространствах SHALL оставаться различимыми.

Для нового worktree каждый объявленный naming input MUST иметь явно переданное JSON value. Defaults, tracker lookup и извлечение ID из текста MUST NOT применяться. Значение MUST пройти объявленную schema до JSON Pointer и существующей проверки безопасного имени. Неизвестные inputs, лишние поля declarations и смешанные binding forms MUST отказываться до claim.

Naming inputs MUST NOT добавляться в WorkflowRevision inputs, task schema, step inputs, compiled package или native graph. Установка и обновление upstream package MUST сохранять project profile и собственные naming schemas потребителя. Compile без naming values SHALL оставаться возможным.

Source set остаётся `openspec/specs/workflow-and-context/spec.md`; ownership не переносится. Profiles `/2`–`/4`, их bindings и compiled identities сохраняют прежнее значение.

#### Scenario: Official workflow retains its closed task schema
- **WHEN** проект запускает неизменённый официальный `aif-classic` с прежним task и отдельным naming input `{source: tracker, id: issue-19}`
- **THEN** Core вычисляет имя по project binding; upstream files, task schema и graph остаются неизменными

#### Scenario: Workflow and naming inputs have the same name
- **WHEN** workflow input и naming input называются `identity`, а binding явно выбирает `naming_input: identity`
- **THEN** Core читает отдельное naming value и не подменяет workflow input

#### Scenario: Invalid metadata is rejected before a claim
- **WHEN** naming value отсутствует, нарушает schema, даёт неверный pointer либо недопустимый компонент имени
- **THEN** prepare/start возвращает typed refusal до создания claim, worktree, Run или dispatch

#### Scenario: Package update retains consumer configuration
- **WHEN** `project workflows update` обновляет upstream package, а naming declarations и schemas находятся в project-owned файлах
- **THEN** update сохраняет consumer bytes и проверяет upstream inventory обычным способом

#### Scenario: Naming does not apply to the selected launch
- **WHEN** запуск использует checkout либо вообще не требует Git Workspace
- **THEN** Core не требует naming values; структурная проверка profile сохраняется, явно переданные неиспользуемые naming values отказываются

### Requirement: План миграции показывает полный schema closure
Read-only prepare SHALL проверять установленный точный consumer package и весь
его dependency closure. План MUST показывать все затронутые schema refs, все
отозванные packages, их status/reason и доступное происхождение lifecycle.
План MUST различать первоначальный trust reason и последующий status reason.
Для каждой схемы план MUST показывать выбранного точного поставщика либо отсутствие выбора.
Поставщик MUST находиться в объявленном closure consumer, иметь проверенные bytes и разрешаемые доверенные зависимости.
План MUST перечислять затронутые текущие и сохранённые Runs и объяснять сохранение их прежних ограничений.
Неполный или превышающий опубликованный предел scan MUST NOT выдавать применимый план.

#### Scenario: Старый пакет содержит несколько общих schemas
- **WHEN** consumer требует несколько schemas, которые объявлял revoked package
- **THEN** план перечисляет все такие refs и состояние покрытия каждого, включая refs после первого отказа Start

#### Scenario: Один schema Ref объявляли два revoked пакета
- **WHEN** два сохранённых revoked пакета объявляли одну требуемую схему
- **THEN** план показывает обе записи отзыва; применимое решение покрывает обе либо prepare сообщает неполное покрытие

#### Scenario: Владелец ещё не выбрал поставщиков
- **WHEN** prepare получает consumer без полного списка выбранных поставщиков схем
- **THEN** он возвращает неприменимый диагностический план с кандидатами и причинами; trust, Runs и claims не меняются

### Requirement: Допуск схем нового Run имеет собственное происхождение
Новый Run с выбранной миграцией SHALL закреплять решение, точный consumer,
schema refs и конкретных поставщиков. Движок MUST проверять эти bindings при
Start и каждом последующем admission, включая вложенную работу.
Решение MUST NOT менять supplier произвольно или распространяться на другой consumer revision.
Старый Run без такого binding MUST сохранять прежний запрет даже при одинаковом schema Ref.
Решение MUST NOT автоматически делать результаты старого revoked Run пригодными для trusted reuse.

#### Scenario: Новый Run продолжает работу после Start
- **WHEN** новый consumer с действующим binding завершает первый шаг и запрашивает следующий
- **THEN** admission использует закреплённое решение и допускает работу при сохранении остальных условий

#### Scenario: Старый Run содержит тот же schema Ref
- **WHEN** старый Run запрашивает admission после применения миграции для нового consumer
- **THEN** прежний revoked pin продолжает блокировать работу; его history и claims не переписываются

#### Scenario: Start не выбирает решение
- **WHEN** consumer запускается без разового flag и без сохранённого выбора владельца после успешного apply
- **THEN** прежняя revocation policy продолжает действовать

### Requirement: Миграция не расширяет исполняемый scope
Разрешение SHALL относиться только к проверенным компонентам вида schema.
Workflow, step, adapter, context, executable bytes и непроверенные refs MUST
сохранять прежние trust checks. Отличающаяся version или digest схемы MUST
требовать нового проверенного плана. Обычный import, alias и повторная компиляция MUST NOT создавать решение миграции.

#### Scenario: Старый package также содержит code
- **WHEN** новый consumer требует executable ref из revoked package наряду с одобренной общей схемой
- **THEN** Start отказывает до создания Run; разрешение схемы не допускает code

#### Scenario: Неизвестный schema Ref добавлен после prepare
- **WHEN** выбранный consumer или его closure требует schema Ref вне одобренного набора
- **THEN** движок не распространяет исключение на этот Ref и возвращает именованный отказ

### Requirement: Пакет разрешает ограниченные параметры сборки
Package SHALL объявлять в `compile-parameters.yaml` (`prifly-compile-parameters/1`) именованные параметры с типом integer, положительными minimum/maximum, default и непустыми bindings. Binding SHALL называть собственную schema через локальный alias и JSON Pointer существующего maxLength строковой schema. Значением поля SHALL быть whole scalar placeholder того же параметра. Compiler MUST отказать неизвестной, чужой, повторной или несовместимой цели. Owner SHALL сохранять значения в `project/compile-values.yaml` (`prifly-compile-values/1`), отдельно от upstream-owned файлов. Неизвестное имя, неправильный тип и значение вне диапазона MUST получать типизированный отказ до Run.

#### Scenario: Default и owner value ограничивают описание
- **WHEN** default равен 12000, а owner value равен 32000
- **THEN** default принимает 12000 и отклоняет 12001; owner value принимает 16557 и 32000, но отклоняет 32001

#### Scenario: Binding не соответствует объявленному полю
- **WHEN** binding называет внешний schema alias, отсутствующий pointer или поле без matching placeholder
- **THEN** compiler отказывает до sealing и не подменяет другую schema

### Requirement: Параметр сборки сохраняет совместимость closure и Run
Compiler MUST применять validated value до проверки task и до sealing refs корня, child workflow и worker. Project-owned consumer MUST получать ту же effective schema через обычный typed binding. Разные значения MUST давать отдельные compiled identities в одной authority. Update MUST сохранять owner file и MUST явно отказать несовместимому оставшемуся значению при последующей compilation. Existing Run MUST сохранять исходные definitions и task bytes. Continue MUST использовать исходный контракт либо явно отказать до эффектов. Source set остаётся `workflow-and-context`; legacy authoring без sidecar сохраняет текущий смысл.

#### Scenario: Два проекта запускают разные пределы
- **WHEN** два проекта с одной author identity выбирают разные допустимые значения в общей authority
- **THEN** оба Run используют свои compiled refs без definition drift и конфликтов shared schemas

#### Scenario: Настройка изменена после запуска
- **WHEN** owner меняет значение либо обновляет пакет
- **THEN** прежний Run сохраняет definitions и полный task, а новая compilation проверяет обновлённую декларацию

### Requirement: Сохранённый выбор относится к точному project launch
Владелец SHALL сохранять выбор существующего SchemaMigrationDecision для одного проекта и launch в одной authority.
Выбор MUST закреплять build key, exact consumer package Ref и exact workflow Ref.
Отсутствие записи MUST сохранять прежний admission.
Установка, update, compile, migration apply, prepare и start MUST NOT самостоятельно создавать либо менять выбор.

#### Scenario: Одна сборка запускается повторно
- **WHEN** владелец сохранил действующее решение и повторяет prepare и start того же launch без разового flag
- **THEN** обе команды выбирают это решение; каждый новый Run закрепляет собственный SchemaMigrationBinding

#### Scenario: Другой launch использует тот же package
- **WHEN** другой launch запускает даже тот же workflow из той же сборки
- **THEN** движок не использует выбор первого launch

#### Scenario: Сборка изменилась
- **WHEN** изменились build key, consumer Ref либо workflow Ref сохранённого launch
- **THEN** движок отказывает до создания Run с причиной и маршрутом проверки; другое разрешение автоматически не выбирается

#### Scenario: Новая authority не содержит выбора
- **WHEN** те же package bytes и project files открывают в другой authority
- **THEN** прежняя authority не передаёт туда выбор или право допуска

#### Scenario: Пакет содержит executable content
- **WHEN** сохранённый выбор сопровождает запуск, требующий отозванный executable ref
- **THEN** прежний запрет code сохраняется; выбор разрешает только schemas существующего решения

### Requirement: A choice can address a named runtime decision

A Core WorkflowRevision v9 choice SHALL accept a typed decision field qualified by producer step and decision ID. Project compile and Run start SHALL check the referenced runtime session-context definition. Older revisions retain their operand grammar.

#### Scenario: A child workflow declares a decision source

- **WHEN** a child choice reads `$decisions.prepare.allow`
- **THEN** the compiler checks the local producer and the package catalogue
- **AND** a missing or preflight-only definition is refused

### Requirement: Строгая проверка использует эффективные определения

Строгая проверка SHALL читать граф после выбора профиля, композиции, вставок, выбора вариантов и разрешения ссылок. Она MUST учитывать точные WorkflowRevision по `id`, `version` и `digest`.

Для `project compile` корни проверки SHALL включать все итоговые workflow-компоненты выбранного пакета. Для `project start` корень SHALL соответствовать выбранному launch. Из каждого корня проверка SHALL включать только дочерние определения, разрешённые по рёбрам вложения штатного компилятора. Она MUST находить Call и Repeat внутри транзитивных дочерних определений, в том числе в ветвях Parallel и body Map. Невызванный workflow из registry, другого launch или списка зависимостей сам по себе MUST NOT стать корнем проверки Start.

Проверка SHALL сохранять штатные границы разрешения ссылок и существующие отказы для недоступных определений, неверных ссылок, недопустимых ключей маршрутов и циклов. Она MUST NOT подбирать другую версию или расширять список разрешённых зависимостей.

#### Scenario: Композиция меняет вызывающий граф

- **WHEN** композиция добавляет Call с пропущенным маршрутом только в выбранный вариант
- **THEN** строгая команда сообщает ID итоговой стадии и точные ссылки на её WorkflowRevision и child
- **AND** проверка другого варианта не получает это нарушение из исходного шаблона или соседнего варианта

#### Scenario: Пакет содержит два независимых графа

- **WHEN** итоговый workflow-компонент с пропущенным маршрутом отсутствует в closure выбранного launch
- **THEN** строгий Compile сообщает пропуск, а строгий Start выбранного launch не отказывает по этой причине

#### Scenario: Ссылка на child не разрешается

- **WHEN** требуемое определение отсутствует или его digest не совпадает
- **THEN** команда возвращает штатный отказ разрешения ссылки или валидации графа

### Requirement: Строгая проверка проверяет покрытие исходов Call и Repeat

Проверка SHALL брать исходы из структурно достижимых стадий `finish` эффективного дочернего графа. Структурная достижимость означает наличие объявленного пути от `entry`. Она не утверждает, что конкретный Run пройдёт по этому пути. Одно объявление в `allowed_outcomes` без `finish` MUST NOT создавать требование покрытия.

Для Call проверка SHALL требовать `on.<outcome>` для каждого такого исхода. Для Repeat проверка SHALL требовать `on_complete.<outcome>`, если исход отсутствует в `continue_on`. Она SHALL требовать тот же маршрут для исхода из `continue_on`, если граф доказывает, что единственный результат успешного вычисления Predicate `until` — `true`. Это правило действует и на последней разрешённой итерации. Проверка SHALL учитывать логические операторы вокруг выражений со ссылками на поля. Она MUST NOT читать значения полей и считать их отсутствующими. Если `true` нельзя доказать по графу, выбор маршрута остаётся за исполнением. Ошибка вычисления сохраняет действующий технический маршрут.

`on_limit`, `on_unknown` и `on_error` MUST NOT покрывать пропущенный `on` или `on_complete`. Техническая ошибка операции, отмена child и verdict шага MUST NOT считаться Outcome завершённого сценария. Проверка MUST NOT синтезировать маршрут или менять решение автора.

#### Scenario: Call возвращает rejected

- **WHEN** в child есть достижимый `finish` с `rejected`, а Call задаёт только `on.succeeded`
- **THEN** строгая команда сообщает о пропуске `on.rejected`
- **AND** после добавления допустимого маршрута для `rejected` это нарушение исчезает

#### Scenario: Repeat завершает итерацию с исходом вне continue_on

- **WHEN** body объявляет достижимый `finish` с `rejected`, а `continue_on` содержит только `succeeded`
- **THEN** проверка требует `on_complete.rejected` независимо от `until`, `on_limit`, `on_unknown` и `on_error`

#### Scenario: Repeat завершает последнюю итерацию при true

- **WHEN** `succeeded` входит в `continue_on`, литеральный `until` истинен, `max_iterations` равен одному и задан `on_limit`
- **THEN** проверка требует `on_complete.succeeded`
- **AND** после добавления маршрута этот пропуск исчезает

#### Scenario: Поле не влияет на истинность until

- **WHEN** исход входит в `continue_on`, а Predicate `until` имеет вид `any(true, exists(поле))`
- **THEN** проверка требует `on_complete` для этого исхода без чтения поля
- **AND** после добавления маршрута этот пропуск исчезает

#### Scenario: Ложное условие не зависит от поля

- **WHEN** исход входит в `continue_on`, а Predicate `until` имеет вид `all(false, exists(поле))`
- **THEN** отсутствие `on_complete` для этого исхода само по себе не создаёт нарушения
- **AND** действующий маршрут технической ошибки сохраняется

#### Scenario: Repeat достигает лимита при false

- **WHEN** body содержит `finish` для `succeeded` и `rejected`, а Repeat задаёт `continue_on: [succeeded]`, ложный литеральный `until`, `on_complete.rejected` и `on_limit`
- **THEN** отсутствие `on_complete.succeeded` не создаёт нарушения строгой проверки

#### Scenario: Допустимый исход отсутствует в графе

- **WHEN** готовое дочернее определение содержит исход в `allowed_outcomes`, но у него нет `finish` для этого исхода
- **THEN** проверка не сообщает о пропущенном маршруте для этого исхода

### Requirement: Исполнение сохраняет собственный отказ при пропущенном маршруте

Строгая проверка SHALL применяться только до новой проектной операции по запросу CLI. Исполнение Call и Repeat MUST продолжать применять маршруты закреплённого определения. Пропущенный маршрут обычного исхода Call SHALL сохранять `unhandled_child_outcome`. Пропуск `on_complete` у Repeat SHALL сохранять `unhandled_outcome`. Существующие правила для лимита, неизвестного условия и технического отказа SHALL действовать отдельно.

#### Scenario: Истинность until зависит от iteration output

- **WHEN** исход входит в `continue_on`, результат `until` действительно зависит от поля, а в Run Predicate даёт `true` и нужного `on_complete` нет
- **THEN** Repeat сохраняет runtime отказ `unhandled_outcome` и не выбирает `on_error`

#### Scenario: Старый Run уже закрепил Call

- **WHEN** сохранённый Run возвращается из child с необработанным исходом
- **THEN** Call применяет прежний маршрут или отказ из закреплённого графа без новой проверки допуска
