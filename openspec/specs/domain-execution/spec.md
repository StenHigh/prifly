# domain-execution Specification

## Purpose

Определяет проверяемое исполнение Pri-Fly: от неизменного входа выбранной
работы до завершения Run, его evidence, effects и совместимого изменения
протокола без скрытых полномочий или утраты истории.

## Requirements

### Requirement: Области исполнения имеют независимую идентичность
Installation, Project, Workspace, Authority и Principal MUST оставаться
разными сущностями. Их roots MUST задаваться независимо, а physical resource
MUST не получать нескольких authority owners из-за разных отображаемых имён.
Remote identity MUST включать provider, account, namespace и resource.

Versioned Project profile MUST храниться в папке проекта отдельно от authority.
Для `/3` эта папка MUST NOT требовать Git. `project init` MUST создавать
profile, отдельную local authority и local configuration с exact Pri-Fly path;
`prifly-run` создаётся только для выбранных hosts. Если skill используется,
он MUST выбирать launch до чтения его inputs. Local state, receipts, artifacts
и claimed worktree MUST оставаться вне папки проекта, а local configuration
MUST быть исключена из Git при его использовании. Raw `--project` MUST означать
authority root, а не каталог profile. `/2` сохраняет прежний Git/host layout.

#### Scenario: Один каталог назван двумя проектами
- **WHEN** два profiles указывают на один physical workspace
- **THEN** система распознаёт общий resource identity без независимых owners

#### Scenario: Project не использует Git
- **WHEN** `/3` profile находится в обычной папке
- **THEN** authority и history остаются вне неё без создания Git или AI scaffolding

### Requirement: Ресурсы Run имеют разные роли и неизменяемые revisions
RunBrief, TaskInput, SourceSnapshot, WorkflowRevision, WorkflowInvocation,
StageActivation, StepDefinition, StepInstance, Attempt, ContextManifest,
ExecutionEnvelope, ArtifactRevision, Evidence, ActionIntent, Approval, Grant,
Admission, ActionDelivery, ControlIntent, ResourceClaim, RunEvent и
Reconciliation MUST сохранять объявленные разные роли и lifecycle. Immutable
объект MUST не менять bytes или смысл после sealing; versioned объект MUST
нести собственную revision и правила отзыва.

#### Scenario: Принимается результат работы
- **WHEN** worker сообщает результат допущенной попытки
- **THEN** он становится artifact, evidence или Result только через их
  отдельные immutable records, а не заменяет исходные данные Run

### Requirement: Вложенное исполнение сохраняет единый Run
Root workflow и все child invocations MUST принадлежать одному Run с общим
journal, CAS, budget и barriers. Каждый child MUST иметь собственные
invocation, activation и execution identities, exact input/output refs и
локальный outcome; он MUST не быть неявным новым RunStart. Вызовы, repeat,
parallel, map и compensation MUST сохранять parent relationship и не
объединять одинаковые definition references в одну работу.

State/read compatibility MUST сохранять реальные child invocations и их
local ready stages без второй root queue. Repeat body invocations MUST быть
последовательными siblings с 1-based iteration и новыми execution identities.

#### Scenario: Один child workflow вызывается дважды
- **WHEN** parent дважды вызывает одну workflow revision
- **THEN** оба вызова имеют разные invocation, activation, step и attempt
  identities, но учитываются в одном root Run

### Requirement: Run закрепляет полный состав исполнения
До исполнения Run MUST lock-ить declared input snapshots, workflow closure,
steps, tools, adapters, schemas, instructions, contexts, configuration, checks
и policy revisions с exact refs. Task-driven Run MUST также закрепить RunBrief;
новый neutral contract MUST сохранять его отсутствие, когда он не объявлен,
без фиктивного `brief_ref`. Старые state/read versions сохраняют обязательный
brief и прежние bytes. Mutable alias разрешается до lock; поздняя правка
package/config/settings MUST не менять активный Run. Недоступные pinned bytes
MUST давать `pinned_resource_unavailable`, не latest version.

Required configuration MUST быть valid до RunStart; optional absence остаётся
отсутствием без hidden default. Repeat MUST lock-ить body closure и независимо
применять initial/next bindings. Emergency deny и revocation проверяются по
текущему состоянию перед эффектом.

#### Scenario: Автор меняет workflow после запуска
- **WHEN** installed workflow изменяется во время активного Run
- **THEN** он продолжает использовать прежние pinned bytes

#### Scenario: Новый Run без brief прочитан после restart
- **WHEN** neutral contract не объявлял RunBrief
- **THEN** compatible reader сохраняет отсутствие brief, а старый reader
  отказывает unsupported version, не реконструирует вымышленный документ

### Requirement: Машинные definitions имеют однозначную форму
Commands и manifests MUST использовать strict UTF-8 JSON: duplicate keys,
повреждённый Unicode, неизвестные safety-critical fields и неподдерживаемые
versions MUST отклоняться. YAML frontend `prifly-workflow/1` MUST
детерминированно преобразовываться в тот же canonical JSON без executable
tags, anchors, ambiguous numbers и неограниченного expansion; он MUST
оставлять доступным каждый field машинной формы.

Digest и подпись MUST использовать объявленную canonicalization version,
сохранять порядок массивов и не менять identifiers скрытой
Unicode/case-нормализацией. Точные финансовые limits MUST не зависеть от JSON
floating point.

#### Scenario: Author использует неоднозначный YAML
- **WHEN** YAML definition содержит alias, executable tag или неоднозначное
  числовое значение
- **THEN** compiler отклоняет definition до validation и locking

### Requirement: Связи данных объявляются точными портами
StepDefinition MUST объявлять input/output ports, schema refs, requiredness,
media types и constraints. Workflow MUST связывать input только с workflow
input, exact producer output или declared literal; поиск «последнего похожего
файла» MUST быть запрещён. Несовместимый format MUST требовать отдельного
converter с собственным evidence.

JSON outputs MUST проверяться по schema, а binary outputs — по descriptor,
media type, integrity и content checker. Наличие JSON Schema MUST не
доказывать смысл binary content.

#### Scenario: Два producer создают похожие artifacts
- **WHEN** downstream stage требует output одного из них
- **THEN** binding указывает exact producer и port либо workflow не проходит
  validation

### Requirement: Artifact принимается только после sealing
ArtifactRevision MUST хранить producer identity, output port, revision,
digest, byte size, media type, schema, timestamp, classification и
provenance. Import внешнего input MUST иметь собственный producer provenance и
не требовать фиктивного worker. Worker MUST завершить запись, artifact store
MUST проверить bytes и seal, а Core MUST transactionally связать revision с
результатом.

Пустой artifact MAY быть принят только когда это допускает content contract.
Публикация artifact MUST быть отдельным effect с pinned digest, target и
проверяемой expected external version; filename или локальный draft MUST не
считаться разрешением на публикацию.

#### Scenario: Upload прерывается до sealing
- **WHEN** storage содержит незавершённый или пустой upload
- **THEN** Run не считает его accepted output только по имени файла

### Requirement: Evidence подтверждает конкретное утверждение
Evidence MUST связывать subject, claim, method, checker/adapter revision,
inputs, runtime/environment, outcome, timestamps, outputs/logs и limitations.
Process exit, schema validity, passing tests, review approval и remote effect
MUST оставаться разными claims. Worker prose MUST не становиться evidence без
независимой проверки.

Mandatory acceptance checks MUST иметь собственные request/result protocol,
admission и provenance. Pending acceptance MUST удерживать candidate bytes до
positive checks или refusal; поздний intake MUST не переписывать settled
producer result. Semantic or human judgement MUST явно сохранять критерии,
материалы, reviewer и ограничения уверенности.

#### Scenario: Проверка сообщает pass
- **WHEN** check process завершился с кодом 0 и вернул valid JSON
- **THEN** Core отдельно проверяет process, schema и содержательный verdict
  перед принятием claim

### Requirement: Reuse требует совместимых оснований
Reuse MUST быть разрешён только при совпадении значимых inputs, code, tool,
runtime, checker, context, preconditions и срока evidence. Semantic subject
MUST определяться rule, а не автоматически полным repository state. Readback,
human approval и permission MUST сохранять собственные freshness и revocation
semantics.

Cache miss MUST идти обычным execution path и cache MUST не быть источником
полномочий. Retention, удаливший нужное evidence, MUST сделать reuse/replay
недоступным, а не заменяться пересказом worker-а.

#### Scenario: Изменились тесты задачи
- **WHEN** cached pass относится к artifact, но тесты или checker изменились
- **THEN** Core не использует этот pass как совместимое reuse evidence

### Requirement: Core детерминированно управляет control loop
Core MUST кодом, а не LLM, проверять schemas, transitions, attempts, hashes,
permissions, leases и state. Semantic judgement MUST приходить через declared
worker, checker или human step как typed DecisionArtifact. DecisionArtifact
MUST не становиться Grant, Approval или произвольной control command.

#### Scenario: Worker предлагает следующий шаг
- **WHEN** worker присылает поле или prose с другим `next_step`
- **THEN** Core игнорирует его как control command и применяет только
  заранее объявленный transition

### Requirement: Исполнение проходит через проверяемые границы control loop
Router MUST только читать authoritative state и объяснять ready/waiting/
finished/blocked projection. Mutation path MUST проверять gates, immutable
inputs, claims и limits, затем выдавать exact envelope; adapter MUST выполнять
только допущенную работу; один writer MUST принимать outcomes и events
atomically.

Result intake MUST сохранять фактический report, проверять identity, schema,
outputs и receipts и передавать их mandatory acceptance checks. Удобная команда
`run` MAY объединять эти действия, но MUST не убирать проверяемые границы или
recovery path между ними.

#### Scenario: Adapter останавливается после dispatch
- **WHEN** процесс прерывается между двумя соседними стадиями control loop
- **THEN** Run сохраняет проверяемое состояние и объявленный recovery path, а
  не предполагает успешный result

### Requirement: ExecutionEnvelope ограничивает одну допущенную попытку
Envelope MUST содержать run, invocation, activation, step, attempt и
admission identities; pinned workflow/step refs; context/input refs; scoped
grants; output contracts; deadlines; budget reservations и claim generations.
Его digest MUST вычисляться после sealing. Одна worker attempt MAY создать
несколько logical operations, но admission MUST быть выдан по каждой exact
operation, а не как blanket authority для будущих arguments.

Prompt renderer MUST быть детерминированной функцией approved instructions и
envelope, не полного parent transcript. Он MUST не позволять package
instructions отменить ограничения user, host или system.

#### Scenario: Worker пытается вызвать новый tool
- **WHEN** envelope допустил одну operation, а worker выбирает другие
  arguments или target
- **THEN** для нового вызова требуется отдельный exact intent и admission

### Requirement: Конкурентные команды принимаются атомарно
Mutation command MUST нести command ID и expected run version. Exact duplicate
MUST вернуть исходный result, а повтор с иным canonical payload MUST
конфликтовать. Единственный writer MUST принимать current version, добавлять
monotonic event sequence и не позволять обходной direct state rewrite.

Result MUST проверяться против active attempt, relevant input/context/
permission/resource generations. Независимый result MAY быть принят с новым
CAS после reread state, но superseded, cancelled или materially stale attempt
MUST быть отклонён с сохранением late evidence. Stop MUST быть монотонным;
release stop MUST требовать current epoch и отдельный admission.

#### Scenario: Две команды конкурируют за один budget
- **WHEN** обе команды используют одну expected run version
- **THEN** commit получает только одна, а другая не оставляет partial
  reservations, claims или events

### Requirement: Время приходит от доверенного источника
Reducer MUST принимать recorded event time, а не читать wall clock. Trusted
authority or clock adapter MUST назначать admission/deadline time; worker
timestamp MUST не продлевать право. Public timestamps MUST быть UTC с `Z`, а
source offset/timezone MAY сохраняться отдельно.

Live timeout MUST использовать monotonic duration в пределах одного boot,
после restart MUST иметь declared conversion. Clock rollback, skew или
неопределённое current time MUST блокировать чувствительный admission до
восстановления.

Проверка срока, пересекающая границу процесса, MUST выполняться по локальному
настенному времени authority: монотонное показание принадлежит сессии часов
своего процесса и за его пределами не сравнимо. Норма MUST называть это прямо.
Пометка неквалифицированного настенного времени MUST описывать непригодность
величины для сравнения между машинами, а не запрет использовать её внутри одной
authority; защита от обратного хода часов MUST сохраняться и отказывать
явно.

#### Scenario: Host clock откатывается
- **WHEN** approval или deadline проверяется после clock rollback
- **THEN** старое client time не продлевает его и Core возвращает безопасный
  отказ при невозможности доверенного сравнения

#### Scenario: Отчёт принимается другим процессом
- **WHEN** отчёт приходит в процесс, чья сессия часов отличается от выдавшей
  задание
- **THEN** срок проверяется по настенному времени authority, и норма называет
  это ограничением сравнения, а не скрытым доверием к непроверяемой величине

### Requirement: Run завершает только доказанный lifecycle outcome
Run MUST переходить через created, ready, running, waiting, stopping,
uncertain, completed, failed или cancelled с declared reason. `completed`
MUST иметь allowed outcome; partial, rejected, no_work и waiver MUST не
маскировать missing mandatory evidence, unfinished mandatory branch или
unknown/pending effect. Cancelled child MUST не выдавать workflow outcome и
MUST удерживать caller blocked до required settlement.

Terminal Run MUST быть доступен для чтения/export или нового связанного Run,
но не для тихого переоткрытия прежней истории.

#### Scenario: Внешний effect остаётся неизвестным
- **WHEN** workflow пытается завершить Run с mandatory unknown effect
- **THEN** Core не переводит Run в completed, failed или cancelled как будто
  obligation settled

### Requirement: Step и Attempt различают предметный и технический исход
StepInstance MUST иметь declared lifecycle и присваивать verdict только
accepted Result. `completed + fail` MUST означать известный отрицательный
предметный result, тогда как technical failure MUST оставаться `failed` без
verdict. Unselected branch MUST не создавать фиктивные skipped instances.

Semantic rework MUST создавать новую iteration и StepInstance. Whole-step
retry MUST требовать safety qualification либо checkpoint/replay protocol и
новый ExecutionAdmission; safe transport redelivery MUST создавать новый
ActionDelivery, сохраняя operation, intent, admission и owning Attempt.
Terminal Run MUST не переоткрываться retry.

#### Scenario: Target просит повторить доставку
- **WHEN** exact operation имеет действующую safe retry qualification
- **THEN** Core создаёт новый delivery ordinal, не запускает worker и не
  создаёт новую Step Attempt

### Requirement: Skip, waiver и no_work не равны pass
Skip MUST означать разрешённое непроведение шага, waiver — recorded owner
decision о допустимом отсутствии проверки, а no_work — доказанное отсутствие
нужной работы. Ни один из этих outcomes MUST не считаться pass по умолчанию.
Если downstream требует output такого шага, workflow MUST объявить compatible
default, иной producer или verified reuse; иначе route MUST быть invalid.

Human rejection MUST иметь собственный declared transition и не обязан
совпадать с согласием. Core MUST не задавать один универсальный смысл отказа
для всех workflows.

#### Scenario: Пропущенный шаг должен был дать output
- **WHEN** следующий stage требует output skipped step
- **THEN** compiler отклоняет route без declared compatible alternative

### Requirement: Intent фиксирует effect до approval
ActionIntent MUST существовать до запроса approval и фиксировать exact
operation, tool/adapter revision, arguments, input digests, target/resource,
preconditions, output contracts/destinations, effect class, scope, owning
attempt и dispatch deadline. Изменение защищённого field MUST создавать новый
intent и approval. Несуществующий будущий artifact MUST не получать
выдуманный digest.

Когда exact objects неизвестны заранее, approval MUST охватывать finite
manifest либо строго bounded selector/grant с измеримыми limits; произвольный
`all` MUST не считаться точным scope.

#### Scenario: После approval изменён recipient
- **WHEN** dispatch использует другой target или protected argument
- **THEN** старый approval не допускает effect и требуется новый intent

### Requirement: Approval и Grant имеют ограниченную силу
Approval MUST хранить state, authenticated actor, intent digest, policy,
expiry и required independence. Atomic consume MUST связать его максимум с
одним logical operation admission; safe delivery retry MUST не потреблять
approval повторно и не продлевать deadline. Grant MUST иметь срок, scope,
capabilities и budgets; каждый admission MUST быть отдельным record и MUST
проверять current revocation/stop.

Owner approval MUST не заменять отсутствующее host или external API
authorization. Grant MUST не расширять свои собственные права.

#### Scenario: Два клиента одновременно consume approval
- **WHEN** они пытаются допустить одну protected operation
- **THEN** максимум один logical admission получает consumed approval

### Requirement: Неизвестный внешний effect блокирует обычную работу
Action delivery lifecycle и effect status MUST быть отдельными. Core MUST
различать not_started, not_applied, applied, partially_applied и unknown;
неизвестный остаток MUST оставаться unknown, а штатный in-flight effect MAY
оставаться pending без перевода Run в uncertain. Terminal Run MUST не иметь
pending effects.

В uncertain Run ordinary admissions MUST быть blocked. Qualified recovery MAY
только повторно доставить ту же exact operation с теми же intent, admission,
arguments и target при действующем durable dedup guarantee и новых checks
current controls/budget. Cancellation или локальный rollback MUST не обещать
откат remote effect; compensation MUST быть новой declared operation.

#### Scenario: Ответ потерян после remote write
- **WHEN** adapter не может доказать, был ли применён отправленный effect
- **THEN** Core сохраняет unknown и не допускает новую ordinary operation до
  reconciliation или qualified recovery

### Requirement: Ручной результат сохраняет evidence и границы policy
Manual action MUST импортироваться с actor, scope, artifact/receipt refs,
declared changes и проверками данного step. Он MUST не записывать force
`pass=true` и MUST invalidировать dependent admissions/evidence, когда меняет
authority или execution environment согласно policy. Break-glass MUST быть
заранее declared limited profile, а не универсальная кнопка обхода.

#### Scenario: Человек выполнил работу вне executor
- **WHEN** он импортирует manual result
- **THEN** Core требует его scoped provenance и required checks, не заменяя
  их необоснованным success verdict

### Requirement: Условия графа используют закрытую типизированную семантику
Conditions MUST быть typed AST над declared facts и ports, а не executable
Python, JavaScript, SQL, template expression или natural language. Exclusive
choice MUST получать ровно одну true branch, `first_match` MUST сохранять
pinned order, а default MUST требовать proven false всех alternatives.
Unknown MUST идти через declared `on_unknown` либо durable
`condition_unknown`; schema error MUST не превращаться в false.

#### Scenario: Условие не получает входных данных
- **WHEN** predicate reference отсутствует или имеет неверную schema
- **THEN** workflow не выбирает default branch как будто condition false

### Requirement: Композиция workflow ограничена и учитывается целиком
Repeat MUST иметь finite max iterations, exit predicate и explicit on-limit
route. Fan-out MUST иметь sealed finite item manifest, stable item identity,
max instances/parallelism и result rules. Call graph MUST не иметь hidden
recursion; child depth, steps и control transitions MUST наследовать общий
Run budget, а локальные limits MUST только сужать policy ceiling.

Repeat MUST создать первую body iteration, проверить until после body и
выбирать declared completion, unknown или limit routes без implicit error
fallback. Expansion, restart или одинаковые definitions MUST не обнулять
consumed budget. Смена allowance MUST быть finite, authorized и не превышать
pinned ceiling.

#### Scenario: Вложенный repeat исчерпывает общий budget
- **WHEN** локальные limits допускают больше работ, чем остаток Run
- **THEN** Core оставляет Run waiting для явного решения и не создаёт часть
  новых children незаметно

### Requirement: Изменение definition создаёт новую совместимую работу
Изменение workflow, input, policy, predicate, schema, authorization,
evidence validity или package resolution MUST не менять active lock. Replan
или fork MUST иметь validated revision и explicit карту изменённых inputs,
stages, permissions, evidence, выполненных effects, reusable и повторяемых
работ. Default path MUST быть новым связанным Run с сохранением provenance;
in-place migration MUST требовать отдельного qualified protocol.

#### Scenario: Author меняет workflow активного Run
- **WHEN** требуется изменить stages или permissions уже запущенной работы
- **THEN** Pri-Fly создаёт validated replan/fork или новый связанный Run, не
  редактируя active route напрямую

### Requirement: Эволюция протокола не переписывает историю Run
Изменение schema, predicate semantics, outcome meanings, authorization,
evidence validity или package resolution MUST рассматриваться как protocol
migration, а не как совместимое изменение только потому, что JSON продолжает
парситься. Поддерживаемый старый Run MUST читать pinned interpreter либо
проверенную migration; при невозможности MUST получать объяснимый refusal и
export/recovery path.

Исправленный reducer/checker MUST иметь новую revision. Revised assessment
MUST оставаться отдельной от исходной audit history и указывать affected
earlier decisions.

#### Scenario: Исправлен defect checker-а
- **WHEN** новая revision меняет оценку прежнего результата
- **THEN** исходные events и outputs сохраняются, а revised assessment явно
  ссылается на новую версию и affected Run

### Requirement: Event и schedule имеют явные границы автоматизации
Trigger MUST закреплять workflow revision, input mapper, identity source,
authority/grant и quota. Event MUST иметь stable source/event identity,
schema и receipt; duplicate, late и out-of-order delivery MUST обрабатываться
по declared contract. Wait correlation MUST включать run, step, attempt и
nonce.

Schedule MUST объявлять timezone, calendar/DST, logical slot,
catch-up/skip/coalesce policy и finite burst budget. Пропущенные slots MUST
не запускать опасные historical actions автоматически. Unattended execution
MUST быть explicitly enabled; эта specification MUST не создавать user
automations сама по себе.

#### Scenario: Timer доставлен повторно после restart
- **WHEN** managed host получает один и тот же durable timeout дважды
- **THEN** он принимает максимум один logical transition для его wait
  generation

### Requirement: Внешняя задача проходит через нейтральный immutable intake
`TaskInput/1` MUST быть read-only document между человеком или read-only
source reader и RunBrief; он MUST не быть workflow или командой стартовать
работу. Его exact bytes MUST стать SourceSnapshot, а `task prepare` MUST
валидировать input и source refs, materialize RunBrief в authority intake и
дедуплицировать повтор тех же bytes.

Intake MUST сохранять raw external text, title, desired outcome, scope,
criteria, source provenance, existing snapshot refs, assumptions и owner
confirmation. `unconfirmed` MAY быть подготовлен, но RunStart MUST его
отклонить. Source metadata MUST не быть credentials или permission; live
attachment MUST сначала стать SourceSnapshot. Новый GitLab, GitHub, Jira или
другой reader MUST создавать тот же TaskInput contract и MUST не получать
write rights только от факта чтения.

#### Scenario: Неподтверждённая задача подготовлена
- **WHEN** owner ещё не дал explicit confirmation выбранной работы
- **THEN** `task prepare` может вернуть проверяемый brief, но RunStart не
  начинает её до подтверждения

### Requirement: Project launch явно связывает Run с выбранным Workspace

Перед первым assisted workspace-write Project launch MUST выбрать один Workspace
для exact repository и зарегистрировать его authority ownership вместе с
admission boundary. Interactive host MUST получить explicit `worktree` или
`checkout` выбор; only non-interactive CLI omission resolves to `worktree`.
`checkout` передаётся явно, чтобы работа велась в текущем checkout repository.
Этот выбор относится к одному Run и не превращает profile, authority root или
repository в синонимы.

#### Scenario: Пользователь выбирает current checkout
- **WHEN** Project launch получает explicit `checkout` mode
- **THEN** новый Run получает Workspace текущего canonical repository checkout,
  а не новый Git worktree

#### Scenario: Non-interactive режим не назван
- **WHEN** direct non-interactive Project launch не получает workspace mode
- **THEN** он выбирает isolated Git worktree и возвращает его exact workspace
  identity

### Requirement: Declared Workspace tree binding сохраняет exact набор ArtifactRevision

StepDefinition MAY объявить конечный список declared Workspace tree bindings
для одного assisted step. Binding с capture называет один declared manifest
output port, optional compatible manifest input port и одну bounded capture
policy: exact file, direct child file или direct child tree; такой binding
допустим только на `workspace_write` step. Начиная со StepDefinition v8
binding MAY быть materialize-only: один compatible manifest input port и та
же bounded capture policy без output port — только на assisted step с
`effects.class: none`; materialize-only binding на `workspace_write` step и
binding с output port на step без `workspace_write` MUST быть отклонены при
компиляции. StepDefinition v5–v7 сохраняют прежнюю форму и meaning.
`WorkspaceTreeManifest` MUST быть sealed JSON ArtifactRevision с one
workspace-relative root, one entrypoint и конечным списком `{relative_path,
ArtifactRef}`. Он не содержит bytes файлов и не выбирает latest artifact.

При входном manifest runtime MUST materialize exact raw bytes всех его entries
перед handoff. После принятого host result runtime MUST capture and seal only
policy-conforming regular files as a new manifest and link it to the declared
output port. Input/output binding MUST preserve prior manifest and contained
ArtifactRevisions in provenance. Materialize-only binding MUST NOT создавать
новый manifest, output port или ArtifactRevision: после settle попытки
materialized entries снимаются, и Run не хранит их как результат шага. Output-only binding MAY accept a typed new
location only within its policy; it MUST NOT accept host-supplied ArtifactRef,
digest или arbitrary path. Directory, glob, symlink и unbounded multi-file
export не являются binding-ом.

#### Scenario: Улучшенный Ultra bundle становится следующим входом
- **WHEN** assisted step с input/output tree binding принимает изменённые
  `index.md` и phase files
- **THEN** его output port содержит sealed новый WorkspaceTreeManifest, а
  следующий binding materialize-ит именно все его exact entries вместо поиска
  плана по имени или JSON-пересказа

#### Scenario: Bundle не capture-ится частично
- **WHEN** host завершает step, но declared tree не содержит entrypoint либо
  одну из required regular entries нельзя seal-ить
- **THEN** result не принимается как успешный и Run сохраняет объяснимый
  refusal без нового WorkspaceTreeManifest

#### Scenario: Read-only gate читает захваченный план
- **WHEN** assisted step с `effects.class: none` объявляет materialize-only
  binding, а его input port связан с WorkspaceTreeManifest, который захватил
  предыдущий step
- **THEN** перед handoff runtime materialize-ит exact entries этого манифеста
  по capture policy, host читает их по declared location, а после settle Run не
  получает нового manifest и не считает дерево изменённым

#### Scenario: Materialize-only binding на шаге с правом записи
- **WHEN** StepDefinition v8 объявляет binding без output port на step с
  `effects.class: workspace_write`
- **THEN** компиляция отказывает named refusal: чтение без захвата на шаге,
  который может писать, оставило бы изменения дерева без manifest

### Requirement: Ответ решения связывается с declared ожидающим входом
Decision request MUST называть Run, expected decision ID, definition digest и
ровно declared input/continuation, который может получить ответ. Accepted
answer MUST пройти catalog schema и current Run generation checks до передачи
ожидающему step. Ответ MUST NOT изменить RunBrief, graph, permissions или
другой step by prose convention.

#### Scenario: Ответ приходит после изменения Run
- **WHEN** host отправляет answer для superseded decision request
- **THEN** Core сохраняет его как late evidence или отклоняет typed diagnostic,
  но не подаёт его текущему step

#### Scenario: Ответ совместим с ожидающим шагом
- **WHEN** current pending request получает valid value для declared input
- **THEN** продолжение получает этот exact typed value и никакой другой step не
  становится ready из-за одного answer

### Requirement: Рабочее окно ассистируемого шага открывается вручением
Рабочее окно ассистируемой попытки MUST отсчитываться от вручения задания
исполнителю, а не от создания попытки. Время, потраченное authority между
созданием попытки и вручением, MUST NOT списываться с рабочего окна. Повторная
доставка того же Attempt MUST переоткрывать окно от нового вручения.

Объявленный срок подхвата MUST либо проверяться при приёме отчёта, либо не
объявляться вовсе. Срок, объявленный и не соблюдаемый, MUST NOT предъявляться
исполнителю как ограничение.

#### Scenario: Подготовка занимает время до вручения
- **WHEN** authority канонизирует конверт, готовит рабочую копию и допускает
  попытку, а вручение происходит позже создания попытки
- **THEN** рабочее окно исполнителя начинается с вручения и не короче
  объявленного, а не уменьшено на время подготовки

#### Scenario: Отчёт приходит после истечения объявленного окна подхвата
- **WHEN** исполнитель начинает работу позже объявленного срока подхвата
- **THEN** система либо отказывает по этому сроку, либо не объявляет его;
  молчаливый приём отчёта после истечения объявленного окна MUST NOT
  происходить

### Requirement: Объявленный класс эффектов и граница его измеримости названы отдельно

Объявленный класс эффектов шага MUST измеряться там, где authority наблюдает
результат: рабочая копия сравнивается при приёме отчёта, и расхождение с
объявленным правом отказывается по имени. Там, где authority наблюдать не
может, класс остаётся объявлением: программа шага идёт с правами пользователя,
и сетевая запись, которую она сделает, ни отказывается, ни фиксируется
квитанцией.

Эта граница MUST быть названа в справочнике авторинга, где класс выбирается, а
не выводиться автором из отсутствия отказа. Отсутствие отказа MUST NOT читаться
как доказательство того, что эффекта не было: непронаблюдаемое и
непроисходившее — разные утверждения, и `class: none` говорит о втором только в
пределах наблюдаемого.

Управляемый путь внешнего изменения MUST оставаться прежним: ActionIntent,
admission и доставка. Сборка, доставку не поддерживающая, MUST называть это в
своём документе возможностей, а внешнее изменение, сделанное вне Run, MUST
называться действием вне Run, а не результатом шага.

#### Scenario: Автор выбирает класс эффектов
- **WHEN** автор читает справочник авторинга, чтобы объявить класс эффектов
- **THEN** он находит там, что измеряется при приёме отчёта и что остаётся
  объявлением, и не выводит второе из первого

#### Scenario: Шагу нужно опубликовать ветку и создать MR
- **WHEN** шаг должен изменить внешнюю систему, а сборка доставку внешнего
  эффекта не поддерживает
- **THEN** это названо как неподдерживаемая возможность, а не как запрет
  конкретной команды, и публикация вне Run называется действием вне Run

#### Scenario: Программа сделала необъявленную сетевую запись
- **WHEN** worker шага с `class: none` обращается к внешней системе
- **THEN** authority этого не наблюдает и не отказывает, и именно поэтому
  граница названа заранее, а не выводится из зелёного отчёта

### Requirement: Исход шага различает суждение о работе и его отсутствие

Словарь исходов шага MUST содержать исход, означающий, что суждение о работе не
вынесено. Он MUST NOT быть оценкой работы: шаг, не сумевший проверить работу,
не сообщает ни о её пригодности, ни о её негодности.

Этот исход MUST быть законным всегда: шаг, вернувший его, MUST сохранять
принятый результат, а не терять его как при недопустимом исходе. Маршрут для
него — отдельный вопрос от его законности.

Движок MUST NOT выводить этот исход сам и MUST NOT переводить в него чужой
служебный статус: различие между «работа не прошла» и «проверить не удалось»
рождается там, где решение принимается, и приходит в отчёте шага.

Исход MUST называть состояние суждения, а не причину его отсутствия. Причина
живёт в диагностике и в собственном отчёте проверки; словарь исходов MUST NOT
превращаться в перечень причин.

#### Scenario: Проверка не смогла вынести суждение
- **WHEN** шаг не смог проверить работу и сообщает об этом своим исходом
- **THEN** принятый результат сохранён, и ни один ответ не называет работу
  негодной

#### Scenario: Движку не сообщили о различии
- **WHEN** проверка сообщает обычный отрицательный исход
- **THEN** движок ведёт Run прежним маршрутом и MUST NOT догадываться о причине

### Requirement: Продолжение переносит только объявленное
Authority SHALL создавать Run продолжения только для workflow, объявившего
продолжение, и только от исходного Run той же authority, чей workflow входит
в объявленный список и который завершился объявленным исходом либо, если
объявлено `from_cancelled`, был отменён. Исходный Run с активной или
неразрешённой execution MUST давать отказ `continuation_source_unsettled`:
что там произошло, неизвестно, и продолжение действовало бы по догадке. Для каждого объявленного источника
authority MUST найти ровно указанный вход, принятый выход стадии корневого
вызова с объявленным вердиктом или исходом либо последний принятый
checkpoint; если стадия исполнялась в корневом вызове несколько раз,
берётся последний принятый по порядку settlement, а неразличимый порядок
MUST давать отказ. Последний принятый checkpoint MUST выбираться среди
принятых результатов всех вызовов Run по порядку settlement. Найденные bytes
MUST проходить схему соответствующего входа нового workflow. Отказ MUST
называть workflow, стадию и порт, которых не хватило, и MUST наступать до
claim и создания Run. Исходный Run, его исход и история MUST оставаться
неизменными; новый Run MUST хранить source Run ID/version и точные
перенесённые ArtifactRevision в fork provenance. Authority MUST NOT читать
содержимое перенесённых артефактов, кроме проверки схемы, и MUST NOT
вычислять входы за workflow.

#### Scenario: Исходный workflow не объявлен
- **WHEN** оператор продолжает Run workflow, которого нет в списке
  объявления
- **THEN** authority отказывает `continuation_source_ineligible` с
  идентификатором исходного workflow и списком допустимых

#### Scenario: Отменённый Run с незавершённой работой в дереве
- **WHEN** драйвер исходного Run убит, Run отменён без неразрешённых эффектов,
  а workflow продолжения объявил `from_cancelled`
- **THEN** продолжение получает объявленные принятые выходы и дерево
  отменённого Run с оставленными файлами

#### Scenario: Отмена оставила неразрешённый эффект
- **WHEN** отменённый исходный Run держит неразрешённую execution
- **THEN** authority отказывает `continuation_source_unsettled` до claim и Run

#### Scenario: Стадия не дала принятого выхода
- **WHEN** в исходном Run объявленная стадия не принята с объявленным
  вердиктом либо не дала объявленный выход
- **THEN** authority отказывает `continuation_source_incomplete`, называя
  стадию и порт

#### Scenario: Checkpoint не сообщён
- **WHEN** объявление требует checkpoint, а исходный Run не принял ни одного
- **THEN** authority отказывает `continuation_source_incomplete`, называя
  checkpoint

#### Scenario: Перенос между разными пакетами
- **WHEN** workflow пакета `A` объявляет продолжение от workflow пакета `B`,
  а исходный Run завершился объявленным исходом
- **THEN** новый Run получает объявленные входы с provenance исходных
  ревизий, а Core не содержит имён ни одного из пакетов

### Requirement: Восстановление работает в дереве исходного Run без условий на стадии
Восстановление технически отказавшего Run SHALL получать claim исходного Run
передачей и исполнять отказавшую стадию в том же дереве, как `run reopen`.
Условия на имя стадии, на содержимое артефакта и на commit рабочего дерева
MUST отсутствовать. Прочие условия переноса префикса — равенство
эффективного контракта, входов, решений и доступность bytes — MUST
сохраняться для любого workflow. Представление плана восстановления MUST
показывать последний принятый checkpoint исходного Run, если workflow его
объявил.

#### Scenario: Workflow без стадии review
- **WHEN** технически отказывает Run workflow, в котором нет стадии с именем
  `review`
- **THEN** план восстановления строится по общему правилу переноса префикса

#### Scenario: Исходный Run в режиме без рабочего дерева
- **WHEN** исходный Run не владел claim рабочего дерева
- **THEN** восстановление создаёт Run без claim и не требует commit

### Requirement: Run возобновляется тем же workflow с точки остановки
Authority SHALL создавать новый Run того же workflow, продолжающий исходный
Run с точки возобновления, если исходный Run технически отказал без исхода,
либо его workflow объявил `resumable` и Run завершился объявленным исходом
или был отменён при объявленном `from_cancelled`. Точкой возобновления MUST
быть: у технического отказа — доказуемо упавшая стадия корневого вызова; у завершённого — стадия корневого
вызова, по чьему принятому результату Run пришёл в finish; у отменённого —
стадия корневого вызова, на которой он был остановлен; либо указанная
оператором завершённая стадия корневого вызова, исполненная раньше этой
точки. Точка возобновления MAY быть `step`, `call` или `repeat`; вложенный
вызов MUST исполняться заново целиком.


При техническом отказе authority MUST различать один исходный сбой и его
распространение через родительские вызовы. Единственная доказуемая цепочка
вложенного отказа MUST давать корневую точку `call` или `repeat`; несколько
независимых отказов либо недостаток evidence для этой связи MUST оставаться
отказом, в том числе при явном выборе более ранней стадии. Settled отказ
подготовки до admission MUST NOT требовать невыданную Attempt и MUST NOT
создавать или перепроверять её предполагаемый результат. Стадия в точке
такого восстановления исполняется заново при обычном допуске.

Новый Run MUST переносить только стадии, принятые до точки возобновления, —
включая принятые программные шаги, — при совпадении эффективного контракта,
входов, решений и профиля модели, как при восстановлении. Стадии после точки
MUST NOT переноситься. Пустой префикс MUST отказываться: это новый запуск.
Claim исходного Run MUST передаваться новому Run целиком; исходный Run, его
исход и история MUST оставаться неизменными. Исходный Run с активной или
неразрешённой execution MUST давать отказ до создания Run.

#### Scenario: Возобновление после partial
- **WHEN** Run объявившего `resumable` workflow завершился `partial`, потому что
  стадия `verify` вернула `blocked`
- **THEN** новый Run переносит принятые стадии до `verify`, начинает с
  `verify` в том же дереве и не исполняет перенесённые стадии снова

#### Scenario: Возобновление с более ранней стадии
- **WHEN** оператор указывает завершённую стадию, исполненную раньше точки
  остановки
- **THEN** новый Run начинает с неё, а она и все стадии после неё исполняются
  заново

#### Scenario: Workflow не объявил возобновление
- **WHEN** Run workflow без `resumable` завершился `partial`
- **THEN** authority отказывает, называя недостающее объявление

#### Scenario: Изменился контракт перенесённой стадии
- **WHEN** в новой редакции пакета эффективный контракт стадии до точки
  возобновления изменился
- **THEN** возобновление отказывает, называя стадию, как восстановление


#### Scenario: Вложенный preparation failure без Attempt
- **WHEN** один settled отказ подготовки вложенного шага до admission распространяется через записанную цепочку родительских `call/repeat`, а source Run не содержит активных либо неопределённых obligations
- **THEN** read-only prepare выбирает соответствующую корневую стадию для нового исполнения и переносит только доказанный префикс до неё, без фиктивной Attempt или revalidation

#### Scenario: Корневой шаг отказал до admission
- **WHEN** settled технический отказ подготовки корневого `step` не создал Attempt и есть непустой совместимый accepted prefix
- **THEN** prepare принимает этот `step` как точку нового исполнения без результата невыданной Attempt

#### Scenario: Ранее принятая root стадия перед вложенным отказом
- **WHEN** после доказуемого nested failure оператор выбирает ранее принятую root стадию
- **THEN** новый Run переносит только префикс перед выбранной стадией, берёт текущий source claim целиком и исполняет выбранную стадию и всё после неё заново

#### Scenario: Независимая неоднозначность
- **WHEN** записаны независимые failed activations либо нельзя доказать единственную цепочку исходного сбоя и его распространения
- **THEN** prepare отказывает без создания Run или изменения claim; указание более ранней стадии не отменяет отказ

#### Scenario: Неверный выбор и пустой prefix
- **WHEN** оператор называет nested, непринятую, более позднюю стадию либо точку с пустым переносимым префиксом
- **THEN** prepare отказывает; текущие source files, принятые inputs/answers и история сохраняются

### Requirement: Ассистируемый шаг объявляет внешнее изменение и его границу

Ассистируемый шаг MAY объявлять, что он изменяет систему, которую authority не
наблюдает. Такое объявление MUST нести границу: систему, изменяющие операции и
точную цель. Объявление без границы MUST быть отказано: «меняю что-то снаружи» —
не разрешение, под которым может действовать хост или которое может просмотреть
владелец.

Границу объявляет автор шага. Authority MUST NOT толковать её значения, выбирать
по ним что-либо или обращаться к названной системе. Он переносит её в задание
как разрешение и его границы — тем же режимом непрозрачности, что соответствие
профиля модели.

Операции MUST называть только изменения. Чтение той же системы изменением не
является, разрешения от authority не требует, и его отсутствие в списке MUST NOT
читаться как запрет.

Шаг с объявленным внешним изменением MUST объявлять retry-класс, при котором
повтор безопасен по его собственному контракту; классы, допускающие слепой
повтор, MUST быть отказаны, потому что второй проход пишет второй раз.

Объявленный класс MUST NOT давать права на рабочую копию: сверка метки
заявленного дерева при приёме отчёта остаётся прежней.

Программный шаг MUST NOT объявлять внешнее изменение: у него нет задания, в
которое переносится разрешение, и нет отчёта, который держится к границе.

Authority MUST NOT представлять ничего из этого доказательством того, что
изменение произошло. Он проверяет наличие и форму отчёта, включая обязательный
выход на объявленном вердикте, и MUST NOT утверждать, что наблюдал внешнюю
запись или сверил её результат.

#### Scenario: Шаг объявляет границу и получает разрешение
- **WHEN** ассистируемый шаг объявляет внешнее изменение с системой, операциями
  и целью
- **THEN** задание несёт разрешение и эту границу дословно, и хост действует
  под тем разрешением, которое объявил шаг

#### Scenario: Объявление без границы
- **WHEN** шаг объявляет класс внешнего изменения и не объявляет границу
- **THEN** отказ называет, что именно должно быть объявлено

#### Scenario: Повтор, который написал бы дважды
- **WHEN** шаг с внешним изменением объявляет retry-класс, допускающий слепой
  повтор
- **THEN** отказ называет этот класс и то, что повтор пишет второй раз

#### Scenario: Чтение той же системы
- **WHEN** хост читает систему, названную в границе, не изменяя её
- **THEN** ни разрешения, ни объявления для этого не требуется

### Requirement: Политика связывает классы эффектов, которые объявила

Запечатанная политика Run MUST ограничивать классы эффектов его шагов тем
списком, который сама объявляет. Список, объявленный и не читаемый ни одной
проверкой, не ограничивает ничего: шаг мог объявить класс, которого его
собственная политика не допускает.

Редакция политики, не объявляющая класс, MUST NOT допускать его, что бы ни
объявлял шаг: разрешение принадлежит политике, а не шагу.

#### Scenario: Шаг объявляет класс, которого политика не допускает
- **WHEN** запечатанная политика перечисляет классы без объявленного шагом
- **THEN** старт отказывает, называя стадию, её класс и то, что политика
  допускает

### Requirement: Объявленный эффект шага — читаемый факт Run

Для каждой шаговой стадии Run authority MUST отвечать при чтении Run, что
объявил её запечатанный шаг: класс эффекта и `retry_class`, а при
`external_write` — ещё и границу (систему, изменяющие операции и цель). Ответ
MUST браться из определения шага, запечатанного в Run, а не из текущего пакета.
Authority MUST NOT представлять этот ответ наблюдением того, что шаг сделал:
это то, что шаг объявил.

#### Scenario: Читатель ищет границу внешней записи
- **WHEN** Run исполнил шаг-программу с `effects.class: external_write` и
  границей
- **THEN** чтение Run называет для этой стадии `external_write`, её
  `retry_class`, систему, операции и цель, не требуя разбирать байты
  определений

#### Scenario: Пакет обновлён после Run
- **WHEN** новая редакция пакета изменила эффект шага, а Run исполнялся
  прежней
- **THEN** чтение Run называет эффект, запечатанный в этом Run

### Requirement: Перенос принятых стадий сохраняется через цепочку возобновлений

Authority SHALL строить проверяемый префикс восстановления или возобновления из собственных принятых стадий source Run и стадий, доказуемо унаследованных им при предыдущем восстановлении или возобновлении. Повторное возобновление MUST NOT отказывать только потому, что до точки остановки нет собственных исполнений source Run. Число предыдущих возобновлений MUST NOT менять смысл переноса; недостаток доступного evidence или поддерживаемого контракта MUST оставаться явным отказом.

Для каждого переноса MUST сохраняться исходные identities WorkflowInvocation, StageActivation, StepInstance и Attempt, когда они существуют, а также происхождение ArtifactRevisions. Проверка MUST учитывать закреплённые определения, bindings, inputs, решения, профили и routes всего переносимого префикса. Доказательства вложенных `call`/`repeat` MUST проверяться в их исходном контексте. EventSequence разных Runs MUST NOT сравниваться как общий порядок исполнения. Унаследованный результат MUST NOT представляться новым исполнением или переносить прежние права.

Префикс SHALL ограничиваться выбранной точкой возобновления: она и её вложенное исполнение выполняются заново, последующие стадии не переносятся. При явном `--from-stage` Authority SHALL разрешать ранее принятую корневую стадию из доказанного унаследованного префикса на тех же основаниях, что и собственную принятую стадию. Вложенная стадия MUST NOT становиться корневой по совпадению имени. Действительно пустой префикс MUST сохранять отказ `resume_prefix_empty`.

Передача MUST брать claim непосредственного source Run с текущим поколением и сохранять дерево целиком, включая tracked и untracked незакоммиченные изменения. История предков MUST NOT давать право забрать дерево у прежнего владельца. Prepare MUST оставаться read-only; start MUST повторно проверять evidence, source version, review digest и ownership до создания нового Run. Source Run, его outcome и исторические результаты MUST оставаться неизменными.

Нормативный source set — `openspec/specs/domain-execution/spec.md`. Старые Runs и published editions читаются с прежним смыслом; новые обязательные wire-поля, если потребуются, публикуются отдельной edition, без переписывания сохранённых состояний.

#### Scenario: Повторная остановка на том же quality frontier
- **WHEN** A принял ранние стадии, B перенёс их и завершился `partial` после вложенного verify → fix → verify на той же корневой стадии
- **THEN** prepare от B доказывает унаследованный префикс, а start создаёт C в текущем дереве B с неизменным dirty diff и снова начинает корневой verify целиком

#### Scenario: Цепочка длиннее двух возобновлений
- **WHEN** C снова допустимо остановился и оператор возобновляет его в D
- **THEN** перенос сохраняет доказанные ранние результаты и их происхождение без повторного исполнения и без ограничения на глубину два

#### Scenario: Source прошёл дальше прежнего frontier
- **WHEN** B перенёс ранние стадии A, принял собственную следующую стадию и остановился позднее
- **THEN** новый Run получает как совместимый унаследованный префикс, так и допустимые собственные результаты B, со всеми требуемыми bindings

#### Scenario: Выбрана унаследованная корневая стадия
- **WHEN** оператор указывает `--from-stage implement`, а implement доказуемо принят предком как корневая стадия и находится до текущего frontier
- **THEN** prepare переносит только стадии до implement и назначает implement и последующие стадии к исполнению заново

#### Scenario: Вложенный fix не является корневой стадией
- **WHEN** оператор указывает имя fix, принятого только внутри quality workflow
- **THEN** выбор отказывает `resume_from_stage_invalid`, объясняя корневую границу, без создания Run или изменения дерева

#### Scenario: Изменилось основание унаследованного результата
- **WHEN** эффективный контракт, input, decision, profile или route переносимой стадии изменился либо нужные pinned bytes или ArtifactRevision недоступны
- **THEN** prepare отказывает с точной причиной и стадией, не выдавая недостаток evidence за пустой префикс и не подставляя другой результат

#### Scenario: Утрачен claim или изменился source после prepare
- **WHEN** claim непосредственного source Run отсутствует или released при требуемом дереве, generation или source version изменилась, либо source содержит active/unresolved execution
- **THEN** start или prepare отказывает по соответствующему основанию до создания нового Run, без передачи claim предка и без нового эффекта

#### Scenario: Источник создан прежней edition
- **WHEN** source содержит валидное recovery provenance прежней поддерживаемой edition
- **THEN** reader проверяет его исходный смысл и использует доступные доказательства без преобразования historical state; неполное evidence даёт объяснимый отказ

### Requirement: Reviewed recovery отменённого writer требует доказанной резолюции

Authority SHALL разрешать новый Run через existing recovery после cancellation и inspected owner resolution writer, если source failed без outcome, settled, не держит активной работы или неизвестных effects и имеет единственную доказанную failure chain. Сохранённые cancellation flags и cancel Stops SHALL оставаться фактами source; они MUST NOT переноситься в новый Run либо очищаться в source. Иные активные Stops MUST сохранять `recover_source_unsettled`.

Owner resolution SHALL подтверждаться связанными journal и diagnostic facts конкретной Attempt после относящегося к ней запроса отмены. Один `resolved_*` diagnostic без journal MUST NOT открывать повтор. Проверка SHALL охватывать вложенные call/repeat; повтор начинается с корневой стадии целиком. `applied` и `not_applied` MUST NOT становиться успешным StepResult. Frontier и все последующие quality stages SHALL исполняться заново; effective prefix mismatch SHALL сохранять именованный отказ. Повторная отмена и цепочка recovery SHALL проверяться на тех же основаниях.

#### Scenario: Consumer отменён до actor write
- **WHEN** owner остановил writer, осмотрел effects, выполнил `resolve not_applied` и source имеет доказанный accepted prefix
- **THEN** reviewed recovery повторяет writer и quality в исходном claim, сохраняя original inputs/base и decisions

#### Scenario: Producer успел оставить partial bytes
- **WHEN** owner выполнил `resolve applied` после осмотра незавершённого PLAN
- **THEN** resolution допускает только проверку recovery; partial bytes не переносятся как принятый output и не дают успешного writer result

#### Scenario: Неизвестность или посторонний stop остались
- **WHEN** effects не разрешены либо source держит активный pause/hold
- **THEN** prepare отказывает `recover_source_unsettled` без создания Run и изменения bytes

#### Scenario: Вложенный writer и повторная отмена
- **WHEN** resolved writer находится в call/repeat либо уже созданный recovery Run отменён снова
- **THEN** planner заново проверяет единственную failure chain и резолюцию текущего source, сохраняя только доказанный prefix

### Requirement: Возобновление переносит завершённый owner_attempt
Authority SHALL включать завершённый `owner_attempt` в переносимый префикс
при совместимом эффективном контракте. Authority SHALL проверять исходную
связь каждого принятого вложенного исполнения с запросом, решением владельца,
целью и отчётом. Префикс SHALL сохранять выходы последнего принятого вложенного вызова.
При отказе владельца префикс SHALL также сохранять `owner_target` и
`owner_report` отклонённого запроса.
Данные решения SHALL сохранять исходное происхождение и MUST NOT разрешать
новую попытку. Новое исполнение контроллера SHALL запросить новое решение.

#### Scenario: Публикация остановилась после принятого ревью

- **WHEN** resumable Run с завершённым вложенным `owner_attempt` остановился на публикации без невыясненного внешнего эффекта
- **THEN** prepare показывает принятые ревью, их выходы и последующие результаты в префиксе
- **AND** start с проверенным digest переносит префикс и допускает публикацию по действующим правилам
