## Purpose

Определяет durable runtime Pri-Fly: детерминированное управление, state,
resources, external effects, recovery и storage без скрытой потери history или
authority.

## Requirements

### Requirement: Ядро управляет выполнением детерминированным кодом

Core MUST валидировать definition, вычислять готовность, выбирать разрешённые
переходы, учитывать limits, выдавать admissions и сохранять решения обычным
детерминированным кодом. LLM допускается только внутри объявленного step и
даёт структурированный input следующей проверки; он не выбирает successor,
не авторизует действие и не меняет state. Пустая установка без packages, Git,
sources и LLM credentials остаётся диагностируемой, а unknown workflow MUST
отказать до effects.

#### Scenario: Запускается пустая установка

- **WHEN** пользователь запрашивает doctor, list или unknown workflow без
  установленного package
- **THEN** диагностика и пустые списки доступны, а unknown workflow не создаёт
  effect

### Requirement: Assisted и managed используют единый протокол authority

`assisted` host только доставляет typed commands и исполняет выданные actions;
он не становится authority переходов и не обещает background work без active
host. `managed` executor обслуживает admitted actions, observations и timers
как отдельный процесс. Его capabilities запуска, проверки результата, отмены,
наблюдения после restart и process identity MUST быть объявлены; отсутствующая
capability недоступна. Interaction с человеком — отдельная ось и не расширяет
права.

Ассистируемый шаг MAY объявлять требование к модели, на которой он хочет быть
исполнен. Объявление MUST быть свойством шага в запечатанном плане, а не
свойством Run, и MUST называть профиль работы, а не провайдера или площадку.
Задача, выдаваемая хосту, MUST нести это объявление, чтобы хост исполнял
названное автором, а не выводил его из своего устройства.

Отчёт по шагу с объявленным профилем MUST называть, что хост с объявлением
сделал: исполнил его и на чём именно, не имеет возможности выбирать, или
сознательно выбрал другое и почему. Отчёт без такого заявления MUST быть
отказан. Движок MUST NOT проверять истинность заявления и MUST NOT
представлять его как подтверждённый выбор модели: у authority нет канала к
существующей сессии хоста и нет способа наблюдать, на чём она шла. Заявление
MUST записываться как наблюдение хоста о себе, тем же режимом честности, что
и неподтверждённые часы срока.

Объявление и заявление MUST NOT требовать новой версии состояния Run: форма
состояния от них не меняется.

Проект MAY задавать, что объявленное имя профиля значит для конкретного хоста.
Такое соответствие MUST быть непрозрачным для runtime: он проверяет форму,
доставляет его хосту и MUST NOT толковать значения, выводить из них поведение
или выбирать по ним что-либо. Командное соответствие живёт там же, где
остальные решения команды о пакете; машинно-локальное — там же, где остальные
решения одной машины, и MUST заменять командную запись целиком, а не
смешиваться с ней по ключам: значение, собранное из двух источников, не писал
никто.

Соответствие, с которым идёт Run, MUST запечатываться при его старте, как
остальная машинно-локальная часть исполнения: правка, сделанная после старта,
MUST быть видимо не частью этого Run. Задача MUST нести соответствие вместе с
объявлением и MUST называть, откуда оно взято. Объявленный профиль без
соответствия MUST доезжать как прежде: отсутствие договорённости — не отказ.

#### Scenario: Нужное решение ждёт человека

- **WHEN** сценарий требует human decision
- **THEN** Run переходит в видимое ожидание и не получает неявного согласия

#### Scenario: Шаг объявил профиль, хост его исполнил

- **WHEN** шаг с объявленным профилем исполнен, и хост называет в отчёте, что
  выполнил объявленное и на чём
- **THEN** отчёт принят, заявление сохранено как наблюдение хоста, и ни один
  ответ не называет его подтверждённым выбором модели

#### Scenario: Площадка хоста не даёт выбирать

- **WHEN** хост не может выбрать модель и говорит это в отчёте
- **THEN** отчёт принят: невозможность, названная честно, не является
  нарушением объявления

#### Scenario: Отчёт промолчал об объявленном профиле

- **WHEN** шаг объявил профиль, а отчёт не называет, что хост с ним сделал
- **THEN** отчёт отказан: единственное, что здесь проверяемо, — наличие
  заявления, и молчание не выдаётся за исполнение

#### Scenario: Проект задал, что имя профиля значит для его хоста

- **WHEN** шаг объявил профиль, а проект задал для текущего хоста
  соответствие ему
- **THEN** задача несёт и объявление, и соответствие, и называет его источник,
  а runtime не выводит из значений никакого поведения

#### Scenario: Машина переопределяет командное соответствие

- **WHEN** машинно-локальная настройка задаёт то же имя профиля, что и
  командная
- **THEN** используется машинная запись целиком, а не смесь двух

#### Scenario: Соответствия для объявленного профиля нет

- **WHEN** шаг объявил профиль, для которого проект ничего не задал
- **THEN** задача несёт объявление без соответствия, и это не отказ: хост
  отвечает честно тем, что у него есть

### Requirement: Assisted handoff не зависит от worker socket

Runtime MUST создавать owner-only local Unix socket только непосредственно
перед запуском managed local worker, которому нужен publication transport.
Assisted handoff, который передаётся существующему host и не запускает local
process, MUST достигать wait без этой зависимости. Если managed worker требует
socket, но платформа запрещает его создать, Run MUST получить stable
`local_socket_unavailable` refusal before process dispatch; это не является
успешным handoff или скрытым fallback transport. `doctor` MUST предварительно
показывать availability этой возможности; это локальная проверка, не promise,
что permission не изменится позже.

#### Scenario: Assisted Project launch на socket-restricted platform

- **WHEN** declared launch доходит до assisted host handoff без managed worker
- **THEN** он ждёт host без создания Unix socket

### Requirement: Reference profile использует одну локальную authority

Reference deployment MUST состоять из Go CLI/library, одной local state
authority, SQLite journal и файлового immutable artifact store. JSON служит
export/projection, но не authority. SQLite WAL допускает local clients одного
host, но не координацию машин; NFS, SMB и sync folder не квалифицируются для
effects. State directory находится вне mutable project, а workers не получают
прямой writable доступ к journal.

#### Scenario: Journal расположен в сетевой папке

- **WHEN** profile использует NFS или SMB для effect authority
- **THEN** qualification profile отклоняется

### Requirement: Run закрепляет полный исполняемый контракт

До start Run MUST pin-ить WorkflowRevision, StepDefinition, port schemas,
policy, package lock, adapter/tool revisions и initial inputs immutable refs
`{id, version, digest}`. Resolver сохраняет конечное dependency closure;
после start используются pinned bytes, а отсутствие pinned version блокирует
исполнение. Изменение workflow, input или policy создаёт новый либо явно
связанный Run и не переписывает history. Digest доказывает bytes, но не trust
автора или побитовую воспроизводимость неimmutable provider.

#### Scenario: Workflow изменён после start

- **WHEN** installed workflow получает новую revision
- **THEN** открытый Run использует pinned bytes либо останавливается без чтения
  новой revision молча

### Requirement: Execution bindings запуска отделены от обычных inputs
Versioned запуск SHALL принимать разрешённые владельцем execution bindings
для exact StepDefinition и CheckDefinition refs выбранного closure отдельно
от typed workflow inputs. Preview, validation и Start MUST использовать один
проверенный набор bindings; executable bytes, argv, supporting files и context
configuration MUST закрепляться прежним механизмом Run lock до dispatch.
Bindings MUST NOT временно или постоянно менять общую конфигурацию authority,
выбирать чужие definitions либо давать новые effects/permissions. Старый путь
без явных bindings MUST сохранять опубликованное разрешение через конфигурацию.
Файлы package MUST читаться confined и закрепляться; никакое package file
MUST NOT исполняться во время obtain, validation или compilation.

#### Scenario: Два запуска используют разные программы
- **WHEN** два packages или две версии step запускаются в одной authority с
  разными разрешёнными execution bindings
- **THEN** каждый Run использует собственные pinned executors после restart,
  а общая authority configuration не изменяется

#### Scenario: Повтор команды меняет executable binding
- **WHEN** прежний command ID повторён с другим binding
- **THEN** система сообщает конфликт команды, не создаёт второй Run и не
  изменяет executor первого

### Requirement: External snapshot и signal имеют точное происхождение

Необязательный SourceSnapshot MUST хранить source ref, external identity и
version при наличии, schema, content digest, время получения и provenance.
Core принимает typed data либо declared opaque bytes, но не интерпретирует
неизвестный предметный текст как instruction и не выдумывает task id. Incoming
signal имеет stable source identity, schema, payload ref, observation и
authentication provenance; duplicate с тем же digest дедуплицируется, другой
digest — conflict. Receipt означает durable receive, не application; unsuitable
или late signal quarantined и не воскрешает closed wait.

#### Scenario: Повторный event меняет payload

- **WHEN** source присылает прежний event id с другим digest
- **THEN** event quarantined как conflict и Run не продвигается

### Requirement: Входы StepInstance согласованы и sealed

Input manifest MUST называть точные producer instances, ports, artifact
revisions, external snapshots и порядок collection. Неявный выбор «последнего
похожего файла» запрещён. Admission читает один consistent journal snapshot;
inputs разных revisions не смешиваются, а mutable file materialize-ится в
sealed snapshot до execution. Evidence reuse требует совпадения relevant
inputs, checker/tool/environment revisions и policy; heartbeat сам по себе его
не инвалидирует.

#### Scenario: Есть два совместимых producer

- **WHEN** input port имеет несколько кандидатов без binding rule
- **THEN** admission отказывает с ambiguity, а не выбирает один из них

### Requirement: Journal хранит единую проверяемую историю

Authority MUST вести append-only event journal с unique Run sequence,
authenticated command receipts, immutable attempts, action deliveries, claims,
artifacts, waits, timers и budget provenance. Materialized state восстанавливается
из journal и versioned checkpoint; unknown event/schema при replay даёт reader
отказ, а не пропуск. Logical records разделяют Run, workflow invocation, stage
activation, StepInstance, Attempt и operation; logs, artifact bytes и
immutable pinned bytes (definitions, context resources, envelopes) не
дублируются в каждом event или checkpoint: они хранятся один раз по digest, а
checkpoint ссылается на них. Переходы состояний записываются как события, а
не как растущее поле checkpoint. Логическая форма и digest Run от этого не
меняются.

#### Scenario: Reader встречает неизвестное событие
- **WHEN** replay не поддерживает сохранённый event type или schema
- **THEN** authority отказывает без частичного восстановления state

#### Scenario: Run принимает сотни команд
- **WHEN** Run с большим pinned closure выполняет много команд
- **THEN** размер истории растёт с числом событий, а не с числом команд,
  умноженным на размер closure

### Requirement: Управляющая команда коммитится атомарно и идемпотентно

Обычная mutable Run command MUST проверять authenticated principal, namespace,
current permission, expected version или generation, pinned inputs, allowed
transition, stop/revocation, claims и budgets в одной transaction с events,
projections, reservations, telemetry samples и durable receipt. Transform под
write lock MUST быть pure: без компиляции определений, запуска процессов,
чтения файлов и работы, растущей с историей authority; всё это выполняется до
transaction, а transform сравнивает digests. Duplicate того же command id и
digest возвращает stored result после current read authorization и не
повторяет effect; другой digest — conflict. Логически тот же запрос,
повторённый с тем же command id, MUST давать тот же digest: часы и другие
недетерминированные значения не входят в protected payload. Сбой
персистентности authority (lock contention, storage) MUST быть записан как
сбой authority и MUST NOT быть представлен как failure worker или входить в
`on_error`. Stop может монотонно ужесточить scope при stale screen version, но
release и resume требуют своих exact checks и не снимают stop неявно.

#### Scenario: Две команды используют одну Run version
- **WHEN** две ordinary mutable commands имеют одинаковую expected version
- **THEN** коммитится только одна, без частичных events, claims или budgets

#### Scenario: Повтор команды с тем же id
- **WHEN** владелец повторяет `waive` или `approval decide` с тем же command
  id после потерянного ответа
- **THEN** authority возвращает stored receipt как duplicate без conflict

#### Scenario: Write lock занят при наблюдении процесса
- **WHEN** другая транзакция удерживает write lock дольше busy timeout во
  время persist наблюдения worker
- **THEN** settlement называет сбой authority, а workflow не идёт по
  `on_error`

### Requirement: Durable storage принимает только sealed bytes

Reference SQLite profile MUST проверять реально включённые WAL, FULL, foreign
keys, supported SQLite build и bounded busy timeout. Artifact upload резервирует
storage, записывает и sync-ит bytes в staging, проверяет size/digest, seal-ит
их и лишь затем коммитит reference. Crash может оставить orphan, но не
successful step с missing blob; GC уважает active upload pins. Missing
referenced blob — integrity incident, а hash не доказывает автора.

#### Scenario: Сбой между sealing и reference commit

- **WHEN** storage падает после sealed blob, но до journal reference
- **THEN** recovery может зарегистрировать orphan, но не публикует completed
  output

### Requirement: Run завершает только известный aggregate outcome

Runtime MUST различать created, ready, running, waiting, stopping, uncertain
и terminal состояния. `completed`, `failed` и `cancelled` не допускаются при
unresolved effect, pending обязательстве или незавершённом cleanup; partial
outcome возможен только по declared aggregate contract. `uncertain` запрещает
new ordinary admissions до reconciliation, но сохраняет visible facts и
recovery actions. Позднее противоречащее evidence создаёт incident, а не
переписывает history.

#### Scenario: Terminal result имеет unknown effect

- **WHEN** workflow достиг предметного result, но effect остаётся unknown
- **THEN** Run не получает terminal status

### Requirement: StepInstance и Attempt имеют разные lifecycle

Runtime MUST различать semantic StepInstance и technical Attempt. Accepted
`fail` либо `needs_revision` завершает StepInstance и выбирает declared path;
technical `failed` не имеет accepted result и обрабатывается safe retry или
`on_error`. Verdict `pass`, `fail`, `needs_revision`, `no_work`, `skipped` и
`waived` не подменяют друг друга. Attempt владеет всем execution step, а каждая
operation имеет отдельную ActionDelivery; retry delivery не создаёт новую
Attempt.

#### Scenario: Worker возвращает техническую ошибку

- **WHEN** terminal result не принят из-за technical failure
- **THEN** StepInstance не получает предметный verdict и следует declared
  technical-error path

### Requirement: Scheduler разворачивает только конечный и честный граф

Definition validation MUST проверять reachable paths, types, ambiguity, finite
bounds и resource requirements. Fan-out и input-driven map закрепляют ordered
sealed membership до first child admission; repeat, nested invocation,
instances и control transitions расходуют общие persistent budgets. Scheduler
принимает slots, claims и reserve одной transaction, применяет declared policy
с stable tie-break и не допускает starvation. Restart, resume, polling и
receipt replay не обнуляют budgets.

#### Scenario: Коллекция меняется после fan-out

- **WHEN** source collection изменена после membership snapshot
- **THEN** новые members не появляются в уже admitted graph

### Requirement: Turn разделяет routing, admission и effect

Read-only router MUST не вызывать tools, не резервировать resources и не
писать journal. ExecutionAdmission допускает конкретную Attempt и scoped
resources, но не unknown tool calls. Каждая proposed external operation создаёт
отдельный immutable ActionIntent и проходит own admission по exact target,
args, approval/grant, claims, budgets, deadlines и current stop/revocation.
Historical approval не обходит новый запрет.

#### Scenario: Worker предлагает второй tool call

- **WHEN** допущенный worker предлагает неизвестную operation
- **THEN** core требует отдельные intent и admission до dispatch

### Requirement: ExecutionEnvelope ограничивает результат конкретной попытки

Envelope MUST содержать protocol version, authority/Run/instance/attempt
identity, execution admission, pinned input/context refs, grants, executor,
resource generations, output contracts и limits без secret environment copy.
Worker возвращает typed result, output refs, receipts и observation provenance,
но не authoritative successor, policy или approval. Core принимает result
только от active Attempt с relevant input/control generations; duplicate
dedup-ится, conflict сохраняется. Независимое изменение global Run version не
обесценивает добросовестный parallel result само по себе.

#### Scenario: Result прислан чужой Attempt

- **WHEN** worker сообщает terminal result с другой attempt identity
- **THEN** core не завершает Step и сохраняет reason и evidence

### Requirement: Контекст и evidence честно описывают свои границы

Fresh-context profile MUST передавать только declared ContextManifest и
различать подтверждённую свежесть, невозможность её подтвердить и нарушение.
Host не добавляет скрытую цель, данные или права; current system, host и user
restrictions применяются поверх pinned package context. Закрытие step требует
declared artifacts, receipts и checker outcome; prose объясняет result, но не
становится evidence. Semantic review допускается лишь с честно названной
моделью или человеком.

Окружение, с которым Run запустит объявленную программу, MUST быть читаемо до
запуска по именам переменных и объявленным местам значений; значения MUST NOT
печататься. Machine-local правка, которая не может достичь уже начатого Run,
MUST называться таковой там, где владелец её делает или ведёт этот Run, а не
оставаться молчаливой.

Отказ, ссылающийся на записанное свидетельство, MUST называть то, что
действительно записано: код завершения программы и границы сохранённого. Если
собственный вывод программы движком не хранится, отказ MUST говорить это, а не
отправлять владельца искать несуществующее.

#### Scenario: Adapter наследует parent transcript

- **WHEN** fresh-context adapter не может исключить скрытую историю родителя
- **THEN** profile не получает qualification свежего context

#### Scenario: Источник объявлен при уже идущем Run

- **WHEN** владелец объявляет источник значения в machine-local настройке, а
  Run, который он ведёт, был запечатан до этого
- **THEN** он узнаёт, что этот Run пойдёт со своим запечатанным окружением, а
  не обнаруживает это по тому, как упала программа

#### Scenario: Программа завершилась ненулевым кодом

- **WHEN** объявленная программа завершилась ненулевым кодом
- **THEN** отказ называет код завершения и то, какое свидетельство записано, а
  какое движком не хранится

### Requirement: External effect имеет отдельный durable ledger

Journal commit не образует distributed transaction с Git, shell, remote SQL,
SaaS или provider. До dispatch каждой external operation MUST иметь logical
identity, exact intent, admission и durable delivery record. Delivery status и
effect status раздельны: `not_started`, `not_applied`, `applied`,
`partially_applied` и `unknown` имеют доказанные условия, а in-flight и
asynchronous acknowledgement могут ещё не знать effect. Unknown блокирует new
conflicting ordinary admissions и terminal finish до causal reconciliation.

#### Scenario: Ответ target потерян

- **WHEN** dispatch мог завершить effect, но receipt потерян
- **THEN** status становится unknown и core не делает blind retry

### Requirement: Capability adapter доказывается для точной operation

Adapter MUST объявлять и квалифицировать idempotency, conditional write,
readback, cancellation, fencing, compensation и bounded cost для exact target
binding и revision. Preliminary read не заменяет conditional write, gateway
lease не заменяет target fencing, а forecast не считается hard cap. Credential
rotation допустима лишь при доказанной той же authority. Assisted reported cost
хранится как observation, а не provider qualification или monetary cap.

#### Scenario: Adapter не доказывает idempotency

- **WHEN** target не подтверждает scope, key, payload и retention duplicate
- **THEN** runtime не обещает один effect от retry

### Requirement: Retry сохраняет identity и unknown effect

Retry MUST иметь declared safe profile, конечные delivery/attempt/deadline
budgets и current permissions. Transport retry создаёт ActionDelivery той же
operation с exact intent, admission и owning Attempt; whole-step retry требует
qualified checkpoint protocol, учитывающий ledger всех прежних operations.
После unknown допускается только qualified reconciliation resend с действующей
exact dedup guarantee; смена args, target, protected field или expired dedup
запрещает retry. Unknown usage остаётся conservatively reserved.

#### Scenario: Нельзя доказать safety whole-step retry

- **WHEN** worker исчез после partial или unknown effect без checkpoint protocol
- **THEN** runtime не запускает новую Attempt автоматически

### Requirement: Partial failure и компенсация остаются видимыми

Workflow MUST заранее объявлять fail-fast либо collect-results, failure paths
и aggregate outcomes. Compensation — новая typed operation с own intent,
permission, claim, evidence и budget; она связывается с original effect, но не
удаляет history. План компенсации задаёт dependency order, preconditions и
failure policy; невозможная компенсация сохраняет residual effect. Неделимость
multiple targets без capability отклоняется до запуска, а не имитируется
последовательностью вызовов.

#### Scenario: Один target уже изменён

- **WHEN** fan-out частично применил effects и следующий target отказал
- **THEN** aggregate и compensation следуют declared contract, а residual
  effect видим пользователю

### Requirement: Claims используют физическую identity и generation

Resource identity MUST обозначать реальный объект и authority, не human title:
physical workspace/volume, DB server/schema/owner или SaaS scope. Claim называет
owner, scope, mode/capacity, generation и observed lease; adapter задаёт conflict
relation, aliases и parent/child scopes. Local authority выдаёт весь
conflict-aware claim set атомарно с admission. Unknown identity или отсутствие
overlap proof даёт отказ либо явно более широкий claim.

#### Scenario: Два Run запрашивают пересекающийся scope

- **WHEN** concurrent admissions имеют конфликтующие physical identities
- **THEN** только допустимый atomic claim set получает admission

### Requirement: Lease не доказывает прекращение старого владельца

Expiry, heartbeat loss и смерть клиента MUST переводить ownership в
suspected/uncertain и требовать probe; PID сверяется с host, boot и start
identity. Reuse возможен после доказанного прекращения либо target fencing,
отвергающего stale generation. Unfenceable unknown request блокирует новый
conflicting admission. Несколько hosts не ведут independent SQLite authorities
одного mutable scope.

#### Scenario: Старый worker всё ещё может работать

- **WHEN** lease истекла, но process или external request не подтверждённо
  остановлен
- **THEN** новый conflicting admission не выдаётся

### Requirement: Isolation profile объявляет реальные границы исполнения

Profile MUST отдельно объявлять filesystem, process, environment/network,
credential и target-data isolation. Worker получает typed argv, controlled cwd,
allowlisted environment и resource handles; task text не конкатенируется в
shell command. Writable workspace принадлежит Attempt/Run и его output seal-ится
отдельно. Git, container и database profiles закрепляют physical identities и
optional: они не навязываются noncoding workflow.

#### Scenario: Workflow не требует Git

- **WHEN** noncoding scenario запускается в isolated profile
- **THEN** отсутствие Git adapter не делает execution недопустимым

### Requirement: Cleanup проверяет ownership и exact generation

Cleanup MUST быть ограниченной durable operation над точной resource identity
и generation. Он удаляет только созданный и всё ещё принадлежащий owner объект;
claim release и process kill не доказывают cleanup. Unknown owner, changed
identity, active descendant или unavailable target блокируют deletion и reuse.
Late cleanup старого generation не может удалить новый resource, а cleanup
failure не скрывается за основным verdict.

#### Scenario: Resource создан заново под прежним именем

- **WHEN** stale cleanup наблюдает name нового generation
- **THEN** runtime не удаляет новый resource

### Requirement: Stop и cancel сохраняют обязательства

Durable stop acknowledgement MUST запрещать новые ordinary admissions и
перечислять ранее admitted work, cancellation, known и unknown effects.
Pause переходит в waiting после safe stop; cancel становится terminal только
при known судьбе admitted actions, иначе Run uncertain. Probe, cancel и
reconcile действуют по separate recovery permissions. Managed executor
прекращает dequeue и перепроверяет admission перед dispatch; assisted host
честно сообщает, удалось ли остановить worker. Scope cancellation не отменяет
siblings неявно. Наблюдатель попытки MUST заканчиваться вместе с вызовом
драйвера, который его создал, на любом выходе этого вызова; он MUST NOT
запрашивать cancellation Run после того, как его попытка завершена.

#### Scenario: Cancel не может проверить remote target

- **WHEN** target недоступен после cancellation request
- **THEN** пользователь видит uncertain obligation, а не ложный terminal cancel

#### Scenario: Вызов драйвера отказал до запуска программы

- **WHEN** вызов драйвера завершает попытку неначатой после того, как запустил
  наблюдателя этой попытки
- **THEN** наблюдатель заканчивается вместе с вызовом и не запрашивает
  cancellation Run, который к этому моменту уже идёт дальше

### Requirement: Recovery классифицирует каждое открытое обязательство

При открытии authority MUST проверить storage/schema/identity и bounded
incremental integrity: события после последнего verified cut проверяются и
отметка сдвигается; полная верификация всей истории выполняется по явной
команде (`doctor`) и никогда не пропускается молча. Затем authority rebuild-ит
materialized state из checkpoint и events и классифицирует каждую open
Attempt, dispatch, upload, claim и budget reservation. Recovery MUST
использовать уже сохранённые доказательства завершения процесса: если journal
содержит наблюдение пустой process group, obligation закрывается как известный
settlement loss с освобождением slot, а не как uncertain; при отсутствии
такого наблюдения после dispatch obligation остаётся uncertain до явной
резолюции. Crash после commit возвращает receipt, crash около external call
требует probe/readback, а crash около sealing/cleanup сохраняет recovery
boundaries. Progress и checkpoint не равны completion; call и repeat replay
используют saved control facts и не создают second child или iteration.

#### Scenario: Crash после effect до local receipt
- **WHEN** target мог применить operation до записи receipt
- **THEN** recovery оставляет effect unknown до target readback или manual
  reconciliation

#### Scenario: Crash после наблюдения пустой process group
- **WHEN** journal содержит `group_empty` для dispatched attempt, а driver
  исчез до settlement
- **THEN** recovery закрывает attempt как settlement loss, освобождает slot и
  не переводит Run в uncertain

#### Scenario: Открытие большой authority
- **WHEN** authority открывается после многих проверенных cuts
- **THEN** проверяются только события после verified cut, а полный скан
  доступен через `doctor`

### Requirement: Resume и fork не переписывают исходный Run

Resume MUST продолжать тот же Run с immutable inputs и definitions после
revalidation current permissions/resources; он не снимает stop и не проходит
completed steps заново. Transport и whole-step retry следуют отдельным
protocols. Fork создаёт новый Run с source provenance и exact source version;
reuse возможен лишь через declared immutable inputs с rechecked port/trust
status. Старые approvals, mutable worker state и safety external effects не
переходят в fork.

Стадия, завершившаяся technical failure в Run, который не достиг ни одного
outcome, MUST быть повторяемой без повторения уже завершённых стадий: их
StepInstance и запечатанные выходы MUST оставаться как есть, а повтор MUST
идти новой Attempt того же StepInstance, сохраняя неудачную в записи. Повтор
MUST перепроверять права и ресурсы заново и MUST NOT наследовать approvals,
grants или незакрытые external effects. Run, достигший outcome, MUST NOT быть
повторяем: accepted вердикт — это ответ на вопрос, а не поломка. Повтор MUST
отказываться, пока есть неразрешённый эффект, активная попытка, действующий
stop или запрошенная отмена.

#### Scenario: Пользователь пытается resume после stop

- **WHEN** stop действует или появился между release и resume
- **THEN** resume отклоняется и не снимает stop

#### Scenario: Программная стадия упала по причине окружения

- **WHEN** стадия завершилась technical failure, Run не достиг outcome, а
  предыдущие стадии завершены и их выходы запечатаны
- **THEN** владелец повторяет эту стадию новой попыткой того же StepInstance,
  завершённые стадии остаются завершёнными и заново не исполняются

#### Scenario: Run ответил на свой вопрос

- **WHEN** Run завершился объявленным outcome, в том числе `rejected` после
  предметного вердикта
- **THEN** повтор отказан: это ответ, а не поломка

#### Scenario: Повтор не возвращает прав

- **WHEN** повтор стадии требует права, которое исходный Run получал
  одобрением или грантом
- **THEN** право требуется заново, а не наследуется вместе с работой

### Requirement: Checkpoint и reader version сохраняют history

Checkpoint MUST хранить schema/reducer version, `as_of_seq`, state digest,
pinned definitions и replay prerequisites. Он ускоряет чтение, но не создаёт
вторую authority; перед purge проверяется воспроизводимость и нужные dedup
records. Migration выполняется при остановленных admissions, с backup и replay
copy, не запускает user tools и не превращает unknown в success. Unsupported
reader или downgrade на incompatible schema отказывает для всей authority.

#### Scenario: Старый binary читает новую state form

- **WHEN** executable не поддерживает сохранённую event или state version
- **THEN** он отказывает для authority, не пропуская новую history

### Requirement: Restore начинается без права на новые effects

Backup MUST включать согласованный journal snapshot, pinned manifests,
referenced blobs, schema/version inventory и recovery metadata; открытый SQLite
файл нельзя копировать как standalone backup. Restore начинает recovery mode
без new effect admissions и не возобновляет старые dispatches автоматически.
После backup утраченные receipts, claims, approval consumption и settlements
unknown до reconciliation. Backup clone не образует active second authority;
recovery требует actual fencing либо доказанной остановки старых owners.

#### Scenario: Backup потерял поздний receipt

- **WHEN** восстановленный journal не содержит external receipt после snapshot
- **THEN** affected scope остаётся blocked до independent ledger/readback

### Requirement: Время поступает как сохранённое наблюдение

Reducer MUST не читать clock, network или environment напрямую: trusted adapter
передаёт typed durable time observation, а replay использует ту же запись.
Deadline учитывает source, boot/process identity и clock anomaly; uncertainty
отказывает admission с expiry. Monotonic components Go time применимы лишь
внутри одного live clock domain и не сериализуются как durable authority.
Managed timers восстанавливаются из journal, а assisted mode не обещает
background wakeup.

#### Scenario: Системные часы переведены назад

- **WHEN** UTC clock jump или source timestamp противоречит deadline
- **THEN** runtime не продлевает разрешение и сохраняет observation для replay

### Requirement: Budgets и backpressure учитывают весь admission

До admission MUST резервироваться limits slots, attempts, capacity, execution,
context/output/storage и enforceable cost. Reserve, transfer, settlement и
release идемпотентны и имеют exact provenance; child invocation не создаёт
новый budget. Unknown effect/usage сохраняет reserve до known outcome.
Measured, provider-reported, reserved и estimated значения различаются, а
missing value — null с причиной. Queue или disk backpressure останавливает
ordinary admission, оставляя bounded recovery reserve.

Необязательная диагностика, записываемая внутри команды (её собственные
sample-записи), подчиняется той же allowance: если пакет diagnostics не
помещается, команда MUST коммититься, а её пакет MUST быть откачен целиком
и не оставлять частичных записей. Отказ пакета телеметрии MUST NOT
превращаться в отказ или подмену исхода самой команды.

#### Scenario: Provider timeout не сообщает стоимость

- **WHEN** external call timed out без usage receipt
- **THEN** cost reserve не освобождается и soft estimate не выдаётся за hard cap

#### Scenario: Диагностика команды не помещается в allowance

- **WHEN** допустимая команда завершилась, её диагностический пакет пересёк
  soft limit хранилища
- **THEN** команда коммитится со своим исходом, ни одна запись её пакета не
  сохраняется, и отказ телеметрии назван в её own telemetry, а не скрыт

### Requirement: Storage соблюдает privacy, retention и erasure boundary

History MUST хранить нужные metadata/reference с classification и access policy;
raw task, prompt, transcript, output и credentials не попадают в общий audit
автоматически. Retention не удаляет active manifests, unresolved receipts,
claims, grants/approval audit или dedup tombstones. GC и erasure журналируются;
для erasure, переживающего old restore, нужен recovery ledger вне rollback
snapshot. До его replay restored content quarantined.

#### Scenario: Старый backup восстановлен после erasure

- **WHEN** актуальный erasure ledger недоступен во время restore
- **THEN** protected content остаётся quarantined и не выдаётся worker

### Requirement: Telemetry и report выводятся из journal

Runtime MUST вести bounded structured logs, correlation и metrics queue,
active/waiting/uncertain runs, conflicts, attempts, retries, orphans, receipts,
WAL/storage, context, provider usage и rework без raw secret/task data. Report
строится из journal и pinned definitions и показывает expected/factual steps,
skip/waiver, claims, input/output refs, checker, budget, unresolved obligations
и allowed continuation. Missing evidence или metric остаётся visible incident
или null, а не pass или zero; historical telemetry versions не смешиваются.
Объявленные limits запроса MUST быть достижимы внутри объявленного
cooperative deadline на qualified fixture; report сверяет digest сохранённых
publications и не выполняет их повторную валидацию процессами.

#### Scenario: Evidence link повреждён
- **WHEN** report встречает missing required evidence
- **THEN** он сообщает integrity incident и не показывает check как pass

#### Scenario: Запрос на объявленном потолке
- **WHEN** telemetry query охватывает максимально допустимое число Runs и
  records
- **THEN** ответ укладывается в объявленный deadline на qualified fixture, а не
  отказывает по нему

### Requirement: Local-1 profile объявляет qualification envelope

Local-1 MUST публиковать hardware/storage configuration, finite limits runs,
attempts, instances, control transitions, fan-out/map, composition depth,
repeat/retry, command, event и artifact size, а также control load и latency
targets. Workspace может только сузить defaults; повышение требует отдельный
profile, admission validation и repeat qualification. Эти числа не являются
измеренной производительностью, пока workload report не фиксирует configuration,
distribution, IO, checkpoint cadence и results.

#### Scenario: Workspace повышает max items

- **WHEN** workspace запрашивает limit выше qualified Local-1 default
- **THEN** admission требует отдельный qualified profile вместо неявного роста

### Requirement: Failure model честно ограничивает RPO и RTO

Profile MUST разделять process crash, power loss, disk/key loss, malicious
administrator и active backup clone. Acknowledged journal durability и recovery
classification заявляются только для qualified storage/configuration; SQLite
не означает backup или high availability. Backup RPO/RTO относятся к safe
read/recovery mode и declared backup envelope, а не automatic external effect
resume; restore exercise выполняется изолированно без production effects.

#### Scenario: Backup не настроен

- **WHEN** installation не имеет qualified backup
- **THEN** runtime не заявляет backup RPO или RTO

### Requirement: Готовность подтверждается воспроизводимой qualification

Release-ready runtime MUST иметь reproducible contract и fault tests для exact
core build, OS, SQLite, filesystem и adapter profiles. Наличие schema, positive
agent narrative или synthetic check вне заявленного scenario не доказывает
готовность. Документация публикует unsupported profiles и protection limits;
real adapter проверяется на безопасном target с разрешением владельца. History
при stop, resource loss и worker prose не подменяется legacy helper или runner.

#### Scenario: Проверен только synthetic adapter

- **WHEN** profile заявляет qualification real external adapter
- **THEN** он требует отдельную разрешённую проверку этого adapter, а не только
  synthetic test

### Requirement: Workspace claim сохраняет exclusivity в обоих Git режимах

Authority MUST distinguish a disposable `worktree` Workspace from a direct
`checkout` Workspace while using the same canonical physical repository
identity, owner and generation rules. A `worktree` claim MAY create and later
clean up only its own confined directory. A `checkout` claim MUST refer to the
current canonical Git checkout and MUST NOT create, delete, switch branch,
reset or clean that checkout.

Конфликт claim MUST определяться **рабочим деревом**, которое claim занимает, а
не репозиторием, которому дерево принадлежит. Два `worktree` claim одного
репозитория по разным путям MUST допускаться одновременно: они делят объекты и
ссылки, которые git сериализует сам, и не делят дерево.

`checkout` claim MUST исключать и MUST быть исключён любым другим активным
claim того же репозитория: он работает в собственном дереве репозитория, где
движок не ограничивает радиус последствий.

Отказ по конфликту MUST называть отношение, а не только препятствие: читатель,
стоящий в собственном worktree, видит другой путь и другую ветку и без этого
заключает, что отказ адресован не ему.

Идентичность занятого каталога MUST проверяться величиной, переживающей
перезапуск машины. Номер тома MUST NOT решать: он перенумеровывается загрузкой,
и сравнение по нему запирало репозиторий навсегда — документированный выход
проверялся тем же сравнением и отвергался им.

#### Scenario: Checkout mode leaves Git topology unchanged
- **WHEN** authority admits a direct checkout Workspace
- **THEN** no Git worktree is added and no branch, HEAD or tracked file is
  changed by admission itself

#### Scenario: Две задачи одной ветки идут рядом
- **WHEN** два Run берут по своему `worktree` одного репозитория от одной базы
- **THEN** оба claim выдаются, каждый со своим путём и своей веткой, и первое
  дерево переживает выдачу второго

#### Scenario: Existing Workspace is held
- **WHEN** another Run requests a Workspace that would occupy a tree an active
  claim already holds — a second `checkout` of that repository, or a `checkout`
  while any claim of it is active
- **THEN** authority rejects the conflicting admission without creating a
  directory or changing the checkout

#### Scenario: Claim переживает перезагрузку машины
- **WHEN** claim, созданный до перезапуска, проверяется после него
- **THEN** каталог опознаётся, работа допускается, и освобождение claim не
  отвергается собственной проверкой идентичности

### Requirement: Runtime confined materialize-ит и capture-ит declared Workspace tree

Runtime MUST materialize и capture-ить declared Workspace tree binding только
в RepositoryWorkspace current WorktreeClaim той Attempt. До записи он MUST
проверить normalized relative root/entry paths, отсутствие traversal,
regular-parent directories и отсутствие symlink escape. Existing bytes каждой
input entry MUST совпадать с pinned ArtifactRevision; output-only target MUST
соответствовать declared capture policy и recorded pre-handoff state. Любое
иное состояние MUST дать stable drift/refusal без автоматической перезаписи
repository file.

Для materialize-only binding runtime MUST materialize exact entries в
RepositoryWorkspace той же WorktreeClaim теми же проверками, MUST снять
отпечаток рабочей копии, по которому измеряется `effect_not_permitted`
read-only step, только после материализации, и MUST снять materialized
entries после settle попытки, не создавая output WorkspaceTreeManifest.
Entry, чьи bytes до handoff уже отличаются от pinned ArtifactRevision,
MUST дать тот же drift refusal, что и у input/output binding.

Capture MUST enumerate only regular files permitted by declared policy,
recheck confinement и entrypoint, seal every entry before creating the output
WorkspaceTreeManifest и сохранить full input provenance. Crash, missing blob,
non-regular entry, extra out-of-policy file или changed-during-capture tree
MUST не создавать accepted output. Binding не расширяет возможности host:
право изменять claimed Workspace остаётся результатом declared
`workspace_write` effect и existing WorktreeClaim.

Размещение, сделанное подготовкой, MUST быть возвращаемым до тех пор, пока
шаг не допущен: если команда, допускающая шаг, отказывает, runtime MUST снять
ровно то, что положила подготовка, и вернуть рабочую папку в состояние, в
котором её застал. Ресурс, через который снимается размещение, MUST жить не
меньше самого отката. Откат MUST NOT трогать то, чего не клал: каталог,
содержащий чужие файлы, остаётся. Пути, которые вернуть не удалось, MUST быть
названы в ответе на этот отказ, а не отброшены: откат, который молчит,
читается одинаково и когда снял всё, и когда не снял ничего.

#### Scenario: Рабочая копия содержит чужое изменение плана
- **WHEN** до handoff declared input plan entry существует с bytes, отличными
  от pinned ArtifactRevision
- **THEN** runtime отказывает до передачи host и не заменяет файл сохранённой
  копией молча

#### Scenario: Ultra bundle captured после handoff
- **WHEN** host завершил workspace-write Attempt и declared direct-child tree
  содержит valid `index.md` и phase files внутри claimed Workspace
- **THEN** runtime сохраняет все exact raw bytes как один sealed output
  WorkspaceTreeManifest с provenance prior input manifest, не читая другой
  похожий план

#### Scenario: Read-only step с materialized планом отчитывается без изменений
- **WHEN** read-only assisted step получил materialized entries и host не
  изменил рабочую копию
- **THEN** submission принимается: отпечаток, снятый после материализации,
  совпадает с состоянием при отчёте, а после settle рабочая копия возвращается
  к состоянию до материализации

#### Scenario: Read-only step изменил дерево рядом с materialized entries
- **WHEN** host read-only step записал файл вне materialized entries или
  изменил materialized entry
- **THEN** submission отказывает `effect_not_permitted` с именами путей, как у
  step без binding

#### Scenario: Допуск отказан после подготовки дерева
- **WHEN** подготовка положила declared input entries в claimed Workspace, а
  команда, допускающая шаг, отказала
- **THEN** положенные подготовкой entries сняты, рабочая папка владельца не
  содержит файлов, которых он не просил, и его собственные файлы в тех же
  каталогах остались нетронутыми

#### Scenario: Откат не смог снять положенное
- **WHEN** откат после отказа не смог удалить часть положенного
- **THEN** ответ называет эти пути вместе с причиной отказа, а код самого
  отказа остаётся прежним

### Requirement: Ожидание решения durable и восстанавливаемо
Runtime MUST persist decision request, allowed response contract, originating
Attempt/Step identity, decision ledger transition и wait reason atomically.
Pending decision MUST prevent its step from speculative retry or successor
selection. Recovery, reconnect and host replacement MUST rehydrate the same
pending request; they MUST NOT redispatch a prior external effect merely to
ask the question again.

#### Scenario: Host завершился во время вопроса
- **WHEN** authority restarts with a pending decision
- **THEN** observation возвращает тот же stable decision ID and request digest,
  а Run остаётся waiting до typed answer, stop или declared refusal

#### Scenario: Два клиента отвечают одновременно
- **WHEN** две valid answer commands используют одну expected Run generation
- **THEN** atomically принимается только одна, а вторая получает conflict без
  второй передачи значения worker-у

### Requirement: Uncertain obligation имеет явное owner-attested разрешение

Authority SHALL предоставлять явную команду разрешения для каждого uncertain
Attempt и CheckExecution. Резолюция MUST записывать actor, объявленный исход
(`not_applied` или `applied`), reason и ссылку на последнее наблюдение
процесса; MUST освобождать удерживаемый admission slot в той же transaction;
MUST закрывать obligation как `failed` без входа в `on_error` и без повторного
исполнения; MUST отказывать, пока foreground driver удерживает lock этого Run.
Резолюция — отдельная control operation, а не resume, cancel или retry.
Absence of a resolution MUST NOT освобождать slot по таймауту.

#### Scenario: Driver уничтожен во время шага
- **WHEN** владелец выполняет resolve для uncertain attempt после crash
- **THEN** slot освобождён, attempt закрыт как failed с объявленным исходом, а
  новый Run может быть admitted без повторного запуска старой работы

#### Scenario: Резолюция во время живого driver
- **WHEN** driver lock этого Run удерживается другим процессом
- **THEN** команда отказывает без изменения состояния

### Requirement: Срок Attempt не является временем жизни Run
Run MUST NOT иметь скрытый часовой срок жизни. Новый timed assisted contract
MUST сохранять конечный рабочий остаток, фазу и observations, необходимые
для продолжения после restart. При переходах между активной доставкой,
объявленным ожиданием и ожиданием повторного допуска остаток MUST не
увеличиваться. Клиентский timestamp, clock rollback и повторная команда MUST
не продлевать право. Assisted wall-clock qualification MUST оставаться
явной; режим не обещает измерение CPU-времени или контроль host process.

Новая доставка MUST связывать exact исходное задание, выбранный ответ,
актуальные сроки и поколение проверяемым digest. Старый envelope MUST не
переписываться. Новые поля и смысл MUST иметь versioned contracts; сохранённые
старые Runs сохраняют прежние bytes и absolute deadlines. Недели ожидания
MUST NOT объявляться поддержкой многонедельного managed OS-процесса.
Нормативный source set — `openspec/specs/runtime-resources/`.

#### Scenario: Восстановление ожидающего Run
- **WHEN** authority снова открыта после двух недель без процесса driver
- **THEN** ожидание, остаток, refs и история восстановлены без нового Run,
  автоматического запуска host или пересчёта бюджета от времени открытия

#### Scenario: Часы идут назад
- **WHEN** новое наблюдение противоречит сохранённой временной границе
- **THEN** чувствительное продолжение отвергается без добавления времени,
  а replay использует прежние принятые observations

### Requirement: Ожидание решения освобождает исполнение но сохраняет обязательства
Новый совместимый host MUST явно передать управление через DecisionRequest,
после которого прежняя доставка не даёт права продолжать работу. Принятое
безопасное ожидание MUST освобождать execution capacity и не учитываться как
исполняемая работа в workflow parallelism. Attempt, pins, outputs, claims и
неурегулированные обязательства MUST сохраняться; ожидание не является
settlement или доказательством остановки чужого OS-процесса. Наличие
незавершённого эффекта, препятствующего безопасной передаче управления,
MUST давать явный отказ до такого освобождения, а не потерю обязательства.

Повторный допуск той же Attempt MUST соблюдать обычные capacity/fairness,
current control, revocation и resource generation checks атомарно с новой
доставкой. Ожидание одной ветви MUST не скрывать отмену, готовую независимую
работу либо результат sibling. Поддержка одного pending question MUST не
выдаваться за несколько одновременных диалогов.

#### Scenario: Один Run ждёт человека а другой исполняется
- **WHEN** при capacity 1 Run A безопасно перешёл к вопросу без finite timeout
- **THEN** независимый Run B может получить slot; A сохраняет свой вопрос и
  не получает вторую исполняемую Attempt до разрешённого повторного допуска

#### Scenario: Ожидающий шаг удерживает checkout
- **WHEN** execution slot освобождён, но claim ещё принадлежит этому Run
- **THEN** другой Run не получает этот checkout по одному истечению lease;
  перед продолжением владелец видит и выполняет требуемый recovery

### Requirement: Истечение и отмена вопроса не создают ложный исход
Истёкшая доставка MUST NOT быть выдана как исполнимая новая задача. Read-only
представление MUST показывать причину и recovery, а не одно бессодержательное
idle. Cancel MUST обрабатываться и при открытом вопросе; отсутствие ответа
не блокирует управляющую команду. Уже переданная host работа MUST NOT получать
выдуманный ProcessOutcome или подтверждение отсутствия эффекта.

При неизвестном значимом исходе MUST сохраняться uncertain obligation и
положенный recovery. При доказанном отсутствии незавершённых значимых
обязательств отмена MUST завершаться без ответа на вопрос. Ни один путь не
должен скрыто повторять прежнюю работу или освобождать чужой claim.

#### Scenario: Отмена шага без значимых эффектов
- **WHEN** владелец отменяет ожидающий вопрос effects:none шага без иных
  неурегулированных обязательств
- **THEN** отмена завершается с сохранённой историей, без фиктивного process
  exit и без принятия позднего host result

#### Scenario: Host мог оставить неизвестный эффект
- **WHEN** ожидание или активная доставка истекли при таком обязательстве
- **THEN** Core сохраняет неопределённость и recovery, не превращает её в
  success, обычный retry или доказанное отсутствие работы

### Requirement: Claim остаётся исключительным ресурсом своего Run
Выдача claimed рабочей копии MUST атомарно закреплять её использование за
одним Run и проверять его при дальнейших admissions и повторных deliveries.
Свободный execution slot, pending decision, restart и истечение lease MUST
NOT передавать тот же ресурс другому Run. Уже существующие legacy holders
MUST не переатрибутироваться; неоднозначность требует recovery. Новые допуски
старых шагов MUST соблюдать текущую защиту без переписывания прошлых Runs.

Истёкший lease MUST NOT отказывать владельцу в допуске работы, пока claim
остаётся привязан к тому же Run и запрашивает его тот же actor. Такой допуск
MUST продлевать lease в той же транзакции. Право продлить lease MUST
принадлежать actor, а не отдельному процессу: владелец, ведущий Run
последовательностью коротких команд, MUST мочь подтвердить, что он жив.
Пауза владельца между шагами MUST NOT требовать отмены Run.

Истечение lease MUST оставаться свидетельством присутствия, а не правом на
ресурс: другому actor и другому Run оно ресурс не передаёт.

Release MUST отвергать незавершённого либо uncertain владельца. Для допустимого
освобождения MUST сначала фиксироваться fence новой выдачи, затем выполняться
cleanup вне write-транзакции; прерывание cleanup MUST сохранять recoverable
состояние. Явное освобождение checkout MUST не менять пользовательские файлы.

#### Scenario: Другой запуск хочет папку ожидающего
- **WHEN** A освободил execution slot при вопросе, а B запрашивает тот же claim
- **THEN** B получает явный отказ владения до выдачи файлов, даже при capacity 1
  и истёкшем lease; независимая работа без этого claim остаётся допустимой

#### Scenario: Освобождение конкурирует с новой выдачей
- **WHEN** release и admission адресованы одной generation claim
- **THEN** атомарный fence оставляет одного допустимого владельца либо отказ;
  filesystem cleanup не выполняется над ресурсом, который уже выдан работе

#### Scenario: Владелец вернулся после паузы длиннее lease
- **WHEN** тот же actor допускает следующий шаг того же Run через время,
  превышающее lease, и другого claim на ту же копию нет
- **THEN** допуск проходит и продлевает lease, а Run не требуется отменять

#### Scenario: Владелец подтверждает присутствие между шагами
- **WHEN** он продлевает lease из нового процесса под тем же actor
- **THEN** lease продлён; идентификатор процесса или сессии часов основанием
  для отказа MUST NOT быть

### Requirement: Локальная очистка сохраняет удерживаемые данные
Локальное обслуживание SHALL удалять только окончательно settled terminal Run без живых attempts/checks, pending operations, unresolved effects и неосвобождённых claims. Сохраняющиеся зависимые Runs SHALL удерживать нужную исходную историю. Проверка и удаление SHALL выполняться при эксклюзивном доступе к authority; занятый процесс не останавливается ради очистки.

#### Scenario: Завершённый статус не доказывает settlement
- **WHEN** у Run остаются pending attempts, effects, claims или операции
- **THEN** удаление этого Run отклоняется независимо от текста terminal status

#### Scenario: Другой процесс использует authority
- **WHEN** exclusive доступ для обслуживания недоступен
- **THEN** операция возвращает отказ без удаления и без прерывания процесса

### Requirement: Сборка мусора защищает ссылки и audit
Удаление Run и его журнала SHALL сохранять command receipts/dedup, authority controls, grants/approval audit и требуемый audit решений/действий. GC SHALL сохранять независимые import artifacts и транзитивно удерживаемые артефакты/provenance/manifests. Неизвестный либо повреждённый граф ссылок MUST NOT трактоваться как пустой. Удаление служебного workspace SHALL ограничиваться каталогом, записанным для удаляемой attempt/check, не затрагивая внешние рабочие папки и цели symlink. План и результат retention SHALL журналироваться; сбой после history commit SHALL оставлять видимую выполненную часть и допускаемые к повторной очистке остатки. Это не erasure из backup.

#### Scenario: Общий артефакт остаётся нужен
- **WHEN** удаляемый и сохраняющийся Run используют одинаковый артефакт либо его provenance
- **THEN** нужные metadata и bytes остаются доступными сохраняющемуся Run

#### Scenario: Рабочий каталог содержит внешнюю ссылку
- **WHEN** служебный workspace удаляемого Run содержит symlink вне authority
- **THEN** очистка не меняет внешнюю цель ссылки

#### Scenario: Повтор старой команды
- **WHEN** приходит retry команды удалённого Run
- **THEN** сохранённая receipt не позволяет считать этот command ID новым разрешением на effect

### Requirement: Claim завершённого Run передаётся связанному Run
Authority SHALL передавать активный claim рабочего дерева завершённого Run
новому Run, созданному продолжением или восстановлением от него, в той же
транзакции, что создаёт новый Run. Передача MUST допускаться только когда
исходный Run завершён без активных Attempts, ожидающей приёмки, решения и
неразрешённых эффектов, claim привязан именно к нему, а идентичность
каталога совпадает с записанной. Передача MUST NOT менять файлы, ветку и
index дерева и MUST увеличивать generation claim. Происхождение передачи
MUST читаться без нового поля: claim привязан к новому Run, а fork
provenance нового Run называет исходный. Claim, освобождённый или
привязанный к другому Run, MUST NOT передаваться.

#### Scenario: Продолжение получает незакоммиченную работу
- **WHEN** исходный Run завершился `partial`, оставив незакоммиченные файлы в
  дереве claim, и создаётся Run продолжения
- **THEN** новый Run получает тот же claim, каталог и файлы при следующей
  generation, а его fork provenance называет исходный Run

#### Scenario: Claim уже освобождён
- **WHEN** claim исходного Run освобождён до продолжения
- **THEN** передача не происходит; продолжение создаёт новый claim по
  обычным правилам, а восстановление отказывает `recover_workspace_released`

### Requirement: Автоматическое освобождение не удаляет незавершённую работу
Освобождение claims завершённых Runs при создании нового claim того же
репозитория SHALL снимать claim в режиме `worktree` только если Run
завершился исходом `succeeded`, `completed_with_waivers` или `no_work`.
Claim Run с исходом `partial` или `rejected`, технически отказавшего без
исхода и отменённого MUST оставаться активным до передачи связанному Run
или явного `claim release`. Claim в режиме `checkout` MAY освобождаться
автоматически как прежде: его освобождение не удаляет файлы.

#### Scenario: Новый запуск после отменённого Run
- **WHEN** Run в режиме `worktree` отменён, а в том же репозитории создаётся
  новый claim
- **THEN** дерево отменённого Run остаётся с его файлами и веткой, а новый
  claim создаётся рядом

#### Scenario: Новый запуск после успешного Run
- **WHEN** Run в режиме `worktree` завершился `succeeded`
- **THEN** его claim освобождается автоматически, как прежде

### Requirement: Освобождение бюджета Registry и установка редакции согласованы

Pri-Fly SHALL считать local и resolvable trusted definitions одним существующим бюджетом Registry. План автоматического вывода editions SHALL быть детерминированным для фиксированного snapshot authority, новой package identity и точного состава definitions. Применение MUST повторно проверить бюджет, package trust/dependencies, держателей и версии затронутых authority records в одной сериализованной границе с установкой; параллельный старт Run или смена trust MUST приводить к отказу устаревшего плана, а не к снятию доверия с используемой редакции. Сбой MUST NOT оставлять частично выведенные editions либо принятую новую edition без заявленного освобождения места.

#### Scenario: Параллельный Run начинает использовать кандидата
- **WHEN** после preview, но до применения новый Run закрепляет старую редакцию-кандидата
- **THEN** изменение отклоняется как устаревшее и этот Run не теряет необходимое разрешение

#### Scenario: Бюджета всё ещё недостаточно
- **WHEN** после защиты держателей, зависимостей и предыдущей редакции сумма definitions превышает лимит
- **THEN** установка возвращает `dependency_limit` с текущим бюджетом и причинами защиты, не меняя packages или Runs

#### Scenario: Повтор команды после сбоя ответа
- **WHEN** клиент повторяет тот же command ID и тот же reviewed план после успешной транзакции
- **THEN** он получает прежний receipt без дополнительного изменения статусов

### Requirement: Read-only repository claim передаётся только объявившему его шагу

Run MUST иметь выбранный и связанный с ним Git claim до допуска шага с `repository_workspace: read_only`. Handoff такого шага MUST нести точный путь, identity и mode claim; его `permitted_effects` MUST оставаться следствием класса эффекта и MUST NOT получать workspace-write permission от факта чтения. Для шага без workspace-write effect проверка неизменности дерева при отчёте MUST сохраняться. Сам Pri-Fly MUST NOT исполнять команды, описанные в тексте assisted step.

#### Scenario: Claim отсутствует
- **WHEN** Run содержит step с read-only декларацией, но selected claim отсутствует
- **THEN** Start отказывает до dispatch и не выдаёт task без рабочего каталога

#### Scenario: Агент получает read-only дерево
- **WHEN** Run со связанным claim доходит до объявившего чтение assisted step
- **THEN** task называет этот claim и путь, но не разрешает запись в дерево

#### Scenario: Агент изменил дерево без права
- **WHEN** host read-only step изменил claimed Git tree до отчёта
- **THEN** отчёт получает отказ `effect_not_permitted`, как и у других шагов без workspace-write effect

### Requirement: Драйвер одного Run не блокирует другой Run проекта
Authority SHALL позволять одновременно исполнять работу разных Run: драйвер MUST держать исключительную блокировку только своего Run, а операции над всей authority (освобождение рабочей копии, очистка хранилища) MUST исключать любой драйвер. Второй драйвер того же Run MUST по-прежнему отказывать `driver_already_active`.

#### Scenario: Две программы разных Run
- **WHEN** у Run A исполняется шаг-программа, и владелец запускает `run drive` для Run B того же проекта
- **THEN** программа Run B стартует, не дожидаясь программы Run A

#### Scenario: Тот же Run дважды
- **WHEN** второй `run drive` запускается для Run, чей драйвер уже работает
- **THEN** он отказывает `driver_already_active`

### Requirement: Допуск попытки учитывает объявленные исключительные ресурсы
Run SHALL запечатывать при старте, какие стадии какие именованные ресурсы занимают; имена ресурсов MUST быть непрозрачны для движка. Попытка стадии SHALL допускаться, только если число активных попыток всех Run authority, занимающих каждый её ресурс, меньше лимита, запечатанного её Run; иначе допуск MUST отказывать `resource_busy`, называя ресурс, лимит и держателя, и MUST NOT создавать попытку, а попытка SHALL допускаться на следующем запуске драйвера после того, как место освободится, без решения владельца. Ресурсы стадии-вызова SHALL наследоваться всеми попытками внутри вызова. Держатели каждого ресурса MUST быть видны в `capacity show` и мониторе.

#### Scenario: Тесты двух Run не идут одновременно
- **WHEN** проект объявил ресурс `heavy` с лимитом 1 и стадии `tests` и `verify`, занимающие его, и у Run A идёт `tests`
- **THEN** допуск `verify` Run B отказывает `resource_busy`, называя ресурс `heavy` и держащий его Run A, попытка не создаётся, а после завершения `tests` Run A следующий `run drive` Run B её допускает

#### Scenario: Лимит больше одного
- **WHEN** лимит ресурса 2, и его занимают две попытки
- **THEN** третья ждёт, а первые две идут одновременно

### Requirement: Unbound claim проверяется по полному согласованному ownership evidence
До привязки unbound WorktreeClaim к Run или его release authority SHALL
проверять всё сохранённое ownership evidence на одном ReadCut. Общий объём
восстановленных snapshots больше 64 МиБ или число Run больше 1000 MUST NOT
сами по себе препятствовать завершению этой проверки. Память проверки SHALL
быть ограничена размером одного допустимого snapshot и ограниченным рабочим
буфером, а не объёмом всей истории. Aggregate limits других bounded read API
MUST сохраняться.

Успешное доказательство отсутствия запрещающего держателя MUST требовать
полного окончания чтения и успешных integrity/compatibility checks. Unknown
state, corruption, недоступное evidence, cancellation и незавершённое чтение
MUST NOT считаться доказательством отсутствия владельца. Binding SHALL
сохранять existing запрет повторного использования claim, уже выданного legacy
Run; release SHALL сохранять существующие settlement/terminal условия.

До фиксации binding или release fence authority SHALL повторно проверять
актуальность ownership доказательства, exact claim generation и resource
identity. Конкурентное изменение relevant evidence MUST вызывать отказ или
новую полную проверку до filesystem deletion. Изменение generation после
проверки MUST NOT позволять удалить новое дерево или передать его stale owner.
Bound claim SHALL сохранять обычный direct Run ownership path без full scan.

#### Scenario: Свободный claim на большой authority
- **WHEN** complete packed/unpacked population превышает 64 МиБ или 1000 Run, а запрещающий holder отсутствует
- **THEN** штатный binding/release завершается без усечения проверки, удаления истории, увеличения scan limit или подмены authority

#### Scenario: Держатель находится за прежним лимитом
- **WHEN** запрещающий legacy holder расположен после 64 МиБ либо после тысячного Run
- **THEN** admission/release отказывается, не удаляет его дерево и не считает просмотренный prefix полной проверкой

#### Scenario: Evidence изменилось перед commit
- **WHEN** между чтением и binding/release commit изменилось ownership evidence или поколение claim
- **THEN** прежнее доказательство не допускает операцию; новая проверка либо named conflict предшествует любому удалению

#### Scenario: Последний snapshot не читается
- **WHEN** после корректного prefix обнаружен corrupt, unknown-version или недоступный snapshot
- **THEN** claim остаётся защищённым, а ошибка называет недоказанное ownership вместо успешной проверки

### Requirement: Authority хранит конечный storage budget как owner control
Authority SHALL иметь effective конечный soft limit allocated logical SQLite
pages, сохраняемый durable вместе с provenance/generation owner changes.
Default для обычной прежней authority SHALL оставаться 512 МиБ до явного
решения владельца; открытие новым binary MUST NOT автоматически повышать его.
Этот limit MUST NOT считаться Run policy budget, scan allowance, размером WAL
или гарантией свободного физического диска.

В первом срезе owner command SHALL только повышать effective limit в
поддержанном конечном range 64 КиБ…64 ГиБ. Unlimited, zero, overflow, снижение,
неизменное значение как новая mutation, target вне range или недостаточный
для текущего committed allocation MUST отказываться. Exact retry ранее
принятой команды SHALL возвращать recorded result идемпотентно.

Изменение SHALL проверять authority identity/epoch, reviewed payload и current
configuration generation атомарно, сохранять actor/reason/command evidence и
не создавать фиктивный Run. Малое control изменение SHALL оставаться
допустимым выше прежнего soft limit, если реальный storage способен его
зафиксировать. При ошибке записи MUST NOT объявляться успешно изменённый limit.

#### Scenario: Владелец повышает исчерпанный allowance
- **WHEN** владелец явно применяет reviewed повышение выше current allocation
- **THEN** finite новое значение и provenance сохраняются атомарно и переживают restart; existing Run/claim/evidence не переписываются

#### Scenario: Два изменения конкурируют
- **WHEN** два requests используют одну configuration generation и разные targets
- **THEN** один commit обновляет control, второй получает named stale conflict; он не заменяет новое значение по устаревшему review

### Requirement: Каждый admission проверяет актуальный persisted storage ceiling
Все existing storage-budget enforcement points SHALL использовать committed
effective limit из authoritative storage в своей write transaction. Уже
открытый store/driver MUST NOT продолжать применять stale process-local
значение после owner update. Legacy storage без нового setting SHALL
сохранять прежний effective default по declared compatibility path.

Повышение MUST NOT отключать ordinary admission checks или расширять
effects/trust/depth/step/capacity/claim permissions. Control/settlement reserve
SHALL сохранять прежний смысл и не финансировать новую работу обходным путём.
Новая работа, не помещающаяся в обновлённый budget, SHALL по-прежнему давать
`storage_budget_exhausted`. Disk-full, corruption, scan и per-snapshot failure
MUST оставаться самостоятельными причинами.

#### Scenario: Driver был открыт до изменения
- **WHEN** owner update закоммичен, а следующий admission исполняет ранее открытый driver
- **THEN** admission видит новое committed ceiling атомарно с проверкой allocation, без reopening для принятия setting

#### Scenario: Новый allowance снова исчерпан
- **WHEN** новая ordinary mutation превысит сохранённый ceiling
- **THEN** mutation отказывается штатно, а control/settlement остаются допустимыми в своей existing boundary

### Requirement: Budget recovery продолжает существующий Run без повтора accepted work
После successful budget update оператор SHALL иметь возможность повторить
ordinary `run drive` того же Run с его текущей lawful frontier. Setting
command MUST NOT самостоятельно dispatch-ить работу, менять Run outcome,
принимать unchecked outputs, сбрасывать pending acceptance или создавать
linked/fork Run. Existing unknown effects и Stops MUST продолжать блокировать
исполнение независимо от свободного budget.

Accepted artifacts, их provenance, claim generation, dirty/untracked Workspace
и source history SHALL сохраняться. Если нужного finite budget недостаточно
либо причина другая, recovery SHALL честно отказать, не удаляя evidence и не
предлагая manual authority substitution как эквивалент.

#### Scenario: Control frontier ждала storage
- **WHEN** Run с accepted fix и control frontier остановился по budget, затем owner явно повысил ceiling
- **THEN** ordinary drive продвигает тот же Run с этой границы, не переисполняя fix и не теряя его дерево/evidence

#### Scenario: Pending checks ещё не прошли
- **WHEN** quota оставила producer output pending acceptance, после чего ceiling повышен
- **THEN** drive выполняет ещё необходимые проверки, сохраняя единственное исполнение producer; setting не превращает pending result в accepted

### Requirement: Читаемое имя выделяется вместе с durable claim reservation

Runtime SHALL сохранять служебный `claim:<64 hex>` независимо от читаемого имени. Новый независимый claim с настроенной основой SHALL получать первое свободное имя в последовательности `base`, `base-02`, `base-03`, …, ограниченной опубликованным пределом. Кандидат SHALL считаться занятым при конфликте с reserved/active/releasing claim, существующим объектом каталога (включая symlink) или Git branch ref и его несовместимым ancestor/descendant ref. Путь проверяется во всём authority ClaimRoot, ref — в common Git repository; учитываются также ветки без worktree.

Проверка доступности, reservation и создание дерева SHALL составлять согласованный протокол: параллельные Pri-Fly callers MUST NOT получить одинаковый путь/ref. Durable `preparing` reservation SHALL предшествовать worktree effects. Внешняя гонка создания каталога/ref SHALL приводить к безопасному выбору следующего кандидата в рамках той же claim identity, либо явному отказу при невозможности доказать отсутствие собственных незавершённых effects. Чужие объекты MUST NOT удаляться/перезаписываться ради освобождения имени. Исчерпание namespace SHALL давать named refusal без Run/dispatch.

Transform команды MUST оставаться чистой функцией snapshot и payload: чтение files/blobs, Git и операции создания/очистки SHALL выполняться вне write-транзакции. Snapshot reservation, generation и command receipt SHALL защищать от stale наблюдений, duplicate creation и удаления чужого ресурса. Имя SHALL выбираться детерминированно из проверенного состояния, без скрытого случайного suffix.

#### Scenario: Три независимых запуска одной задачи
- **WHEN** `base` и `base-02` заняты claims либо оставшимися Git refs, а третий запуск создаёт новое дерево
- **THEN** новый claim сохраняет `base-03` и `prifly/base-03`, не затрагивая первых владельцев

#### Scenario: Конкурентные старты и общий корень
- **WHEN** два разных command ID одновременно запрашивают одинаковую основу, в том числе из разных repositories одной authority
- **THEN** оба успешных claim получают разные фактические каталоги; для одного repository различаются и refs, чужие деревья остаются неизменными

#### Scenario: Внешняя ветка появилась после наблюдения
- **WHEN** другой Git actor занял выбранный ref после preflight availability read
- **THEN** Pri-Fly не перезаписывает ref, безопасно учитывает коллизию под той же claim identity либо оставляет диагностируемый preparing claim при unknown effects

#### Scenario: Процесс прервался при подготовке
- **WHEN** reservation записана, но создание дерева/подтверждение identity не закончено
- **THEN** остаётся обнаруживаемый preparing claim с записанным выбранным именем; повтор не выдаёт это имя другому claim, неизвестная собственность не трактуется как разрешение cleanup

### Requirement: Идемпотентность и lifecycle используют сохранённые имена

Повтор того же semantic command payload SHALL возвращать прежний claim/result либо его явно незавершённое состояние, без нового suffix, дерева или Run. Изменённые naming data под тем же command ID MUST давать обычный idempotency conflict. Receipt MUST связывать команду с claim identity независимо от allocator retries и меняющейся доступности имён.

Admission, handoff, diagnostics, continue/recover и release SHALL брать path/branch из claim. Передача существующего claim SHALL сохранять path/branch при штатном повышении generation. Изменение профиля или входов именования MUST NOT переименовывать дерево либо препятствовать допустимой передаче из-за повторного вычисления шаблона. Продолжение, которому по прежнему контракту нужен новый claim, SHALL выделять новое имя; recover с освобождённым claim SHALL сохранять существующий отказ.

Release SHALL удалять только доказанно принадлежащие claim дерево/ref с existing ownership/generation fences; ручной rename, перемещение и редактирование authority MUST NOT требоваться для штатного случая. Без настройки и для legacy claims SHALL сохраняться прежние identity, пути, branch и admission semantics. Настройка MUST NOT вводить repository-wide exclusion для независимых worktrees.

Текущий source set — `openspec/specs/runtime-resources/spec.md`; ownership не переносится, saved Run contracts не переинтерпретируются.

#### Scenario: Ответ start потерян
- **WHEN** caller повторяет команду, уже создавшую named claim и Run
- **THEN** он получает те же claim/path/branch/Run; свободный следующий suffix не расходуется

#### Scenario: Продолжение получает существующее дерево
- **WHEN** continue/recover передаёт claim исходного Run после изменения naming template
- **THEN** передаются прежние path/branch и файлы с новой generation, новое имя не выделяется

#### Scenario: Штатная очистка и повторное использование
- **WHEN** освобождается допустимый named claim с доказанной identity
- **THEN** cleanup работает по сохранённым path/branch; имя вновь доступно только если claim больше не резервирует его и каталог/ref действительно отсутствуют

#### Scenario: Исторический claim читается новым binary
- **WHEN** claim не содержит naming metadata и использует прежний hash path/branch
- **THEN** чтение, admission, передача и release сохраняют прежнее поведение без автоматического rename

### Requirement: Claim preserves the original project naming snapshot

Новый claim с project-owned naming inputs SHALL сохранять immutable snapshot declaration, JSON schemas, canonical values и digests вместе с naming allocation evidence. Snapshot SHALL поступать проверенным payload до durable reservation. Его общий canonical UTF-8 JSON размер MUST NOT превышать 128 KiB. Existing command/result ceilings MUST сохраняться; serialized carriers с повторным snapshot MUST проверяться до effects. Новый claims record SHALL иметь bounded strict reader с existing state ceiling 16 MiB. Prospective record MUST проверяться до reservation, в том числе повторно внутри pure transform до mutation. Transform MUST NOT читать naming files, schemas или blobs внутри write-транзакции.

Idempotency SHALL учитывать полный naming snapshot. Повтор принятой команды SHALL возвращать исходный результат; изменённый snapshot под тем же command ID MUST давать idempotency conflict. Existing allocation, ownership, generation, cleanup и collision semantics SHALL сохраняться.

Continue/resume/recover с передачей существующего claim SHALL сохранять snapshot, claim identity, path и branch. Штатное повышение generation SHALL сохраняться. Изменение либо удаление project policy, schema или файлов значений MUST NOT требовать повторного ввода naming values и MUST NOT переименовывать дерево.

Если существующий continuation contract требует новый claim, Core SHALL использовать сохранённый snapshot источника с прежней основой и обычным collision policy. Он MUST NOT подставлять текущие defaults. Переданный continuation override naming inputs MUST отказываться явно. Legacy Runs без такого snapshot SHALL сохранять прежний continuation path без синтеза metadata.

Source set остаётся `openspec/specs/runtime-resources/spec.md`; ownership не переносится. Snapshot является metadata claim и MUST NOT менять WorkflowRevision, Run task inputs или смысл принятых результатов.

#### Scenario: Continue ignores changed project naming files
- **WHEN** source claim содержит snapshot, а проект изменил template, schema и value file
- **THEN** продолжение передаёт прежний claim и snapshot с штатной новой generation без чтения новых naming values

#### Scenario: A continuation needs a new worktree
- **WHEN** существующий контракт продолжения требует новый claim от выбранного commit, а source claim содержит naming snapshot
- **THEN** Core использует прежнюю основу и первый свободный suffix; новый snapshot из текущих project files не создаётся

#### Scenario: Restart preserves original input evidence
- **WHEN** authority закрыта и повторно открыта после принятого start
- **THEN** read/continue возвращают исходные naming values и digests без обращения к исходным файлам

#### Scenario: A legacy source has no naming input snapshot
- **WHEN** caller продолжает Run, созданный до project-owned naming inputs
- **THEN** Core сохраняет прежнее поведение и не требует новых metadata или profile migration

### Requirement: Хост продолжает тот же Run после освобождения именованного ресурса

Для явно включённой возможности Core SHALL сохранять ожидание именованного ресурса для готовой StageActivation текущего Run. Неудачный допуск MUST возвращать причину занятости и MUST NOT создавать Attempt, расходовать технический повтор или завершать Run. Контракт действует в одной authority и использует объявленные проектом ресурсы и действующие правила допуска.

Работающий совместимый хост SHALL обнаруживать возможность продолжения и автоматически запрашивать допуск той же StageActivation в том же Run. После перезапуска он SHALL сверять сохранённые ожидания и доступность ресурсов. Смена доступности SHALL быть обнаружима и при неизменной версии ожидающего Run. Ручное решение или запуск нового Run MUST NOT требоваться для обычного освобождения ресурса.

Допуск SHALL заново проверять все нужные ресурсы, общий допуск, паузу, остановку и текущую StageActivation. Повторное или устаревшее пробуждение MUST NOT создавать две попытки. Когда совместимый хост недоступен, ожидание SHALL сохраняться до следующей сверки. Прежний путь явного вызова драйвера SHALL оставаться доступен на поддерживаемом профиле.

#### Scenario: Ресурс освобождён при неизменной версии ожидающего Run

- **WHEN** Run B ждёт ресурс, Run A освобождает его, а версия Run B не менялась
- **THEN** работающий хост обнаруживает доступность и продолжает ту же стадию Run B без ответа человека
- **AND** при допуске создаётся одна Attempt и ID Run B сохраняется

#### Scenario: Хост пропустил освобождение во время перезапуска

- **WHEN** хост перестал работать, ожидаемый ресурс освободился, затем хост вернулся
- **THEN** сверка находит сохранённое ожидание и проверяет возможность допуска того же Run
- **AND** при повторном занятии ресурса или при паузе стадия продолжает ждать

#### Scenario: Прежний профиль

- **WHEN** Run не включал эту возможность
- **THEN** обычный `resource_busy` и допуск при следующем явном вызове драйвера сохраняют прежнюю семантику

### Requirement: Authority хранит имя отдельно от исполнения Run

Authority SHALL хранить имя в изменяемых метаданных того же Run. Изменение имени MUST сохранять ID, закреплённые входы, состояние исполнения, историю и связи эпика. Authority SHALL разрешать изменение существующего Run только оператору с правом управления. Удалённый, недоступный или чужой Run MUST получить отказ.

Authority SHALL принимать имя как непустую строку после удаления пробелов по краям. При новом запуске начальное имя SHALL сохраняться атомарно с созданием Run. Повтор команды запуска SHALL возвращать исходный Run и сохранять его текущее имя. Authority SHALL читать старые Run без метаданных имени.

#### Scenario: Активный или завершённый Run получает новое имя

- **WHEN** оператор задаёт непустое имя существующему активному или завершённому Run
- **THEN** authority сохраняет новое имя и возвращает тот же Run с прежними входами, историей исполнения и связями

#### Scenario: Повтор запуска после переименования

- **WHEN** оператор переименовывает Run и повторяет уже принятую команду запуска
- **THEN** authority возвращает исходный Run с именем, которое сохранил оператор

#### Scenario: Пустое имя или неизвестный Run

- **WHEN** запрос содержит имя из пробелов или неизвестный Run ID
- **THEN** authority отклоняет запрос и сохраняет прежние данные

### Requirement: Recovery после резолюции сохраняет native workspace guards

Reviewed recovery отменённого writer SHALL передавать единственный existing claim обычным способом с повышением generation, не меняя path/branch/base. Prepare MUST NOT писать source, claim или рабочие bytes. Native workspace tree materialization/capture SHALL сохранять existing guards: занятый exact producer output даёт `workspace_tree_output_exists` с точным путём и действием владельца; несовпадение с sealed manifest даёт `workspace_tree_input_drift`. Эти проверки SHALL выполняться при native preparation Attempt, включая replay вложенной корневой стадии.

Partial unsealed PLAN MUST NOT автоматически удаляться, перезаписываться или становиться manifest. После осмотра owner SHALL явно сохранить его вне занятого capture path и освободить путь, затем повторить reviewed recovery от source, который сейчас владеет claim. Consumer materialization MAY использовать уже существующие точные bytes sealed manifest; `not_applied` MUST NOT удалять их как actor output.

#### Scenario: Занятый producer output
- **WHEN** повтор producer достигает native admission при существующем partial PLAN
- **THEN** Attempt не выдаётся, named refusal сохраняет bytes, а владелец видит требуемое освобождение capture path

#### Scenario: Owner освободил capture path
- **WHEN** owner сохранил partial bytes отдельно и явно освободил занятый путь
- **THEN** новый reviewed recovery от текущего владельца claim может выдать producer без подмены original inputs или принятых результатов

#### Scenario: Consumer использует ранее материализованный input
- **WHEN** отменённый consumer разрешён `not_applied`, а existing input совпадает с sealed manifest
- **THEN** повтор использует exact bytes и сохраняет остальные tracked/untracked owner files

### Requirement: Удаление эпика допускает только доказанно принадлежащие ему рабочие копии

Предпросмотр SHALL перечислять рабочие копии всех выбранных Run, в том числе копии с уже освобождённым claim. Для каждой копии Authority SHALL сверять сохранённое владение и текущее состояние Git. Копия, которую Git и Authority подтверждают как уже отсутствующую, SHALL отображаться как отсутствующая.

Authority MUST допускать удаление только той копии, которую Pri-Fly создал исключительно для выбранного эпика. Совпадение пути или имени ветки не доказывает владение. Пользовательский checkout, новый владелец пути, изменившаяся идентичность, недоступный репозиторий и сомнение в принадлежности MUST блокировать операцию. Для сохранившейся старой копии Authority MUST отказать, если общий учёт и сохранённая идентичность не подтверждают владение. Локальные изменения и коммиты, доступность которых не подтверждена после удаления, MUST также блокировать операцию. Владелец SHALL видеть причину для каждого заблокированного объекта.

#### Scenario: Claim прошлой попытки уже освобождён

- **WHEN** запись освобождённого claim указывает на сохранившуюся копию, а владение и безопасность Git подтверждены
- **THEN** копия входит в предпросмотр и может быть удалена после подтверждения

#### Scenario: Копия содержит локальную работу

- **WHEN** у любой копии есть изменения отслеживаемых файлов, локальные неотслеживаемые файлы или коммиты без независимой сохраняемой ссылки
- **THEN** удаление эпика блокируется до новых предпросмотра и подтверждения

#### Scenario: Путь занял другой claim

- **WHEN** Git и Authority показывают нового владельца по пути исторической рабочей копии
- **THEN** операция сохраняет чужую копию и показывает конфликт владения

### Requirement: Authority учитывают владение одним Git-ресурсом совместно

Совместимые Authority SHALL использовать общий durable учёт и блокировку в общем Git-репозитории. Учёт MUST связывать Authority, claim, путь, режим и доказательство создания рабочей копии. Core SHALL сверять общий учёт при выдаче claim и перед удалением копии. Он MUST удерживать блокировку при проверке и удалении. Запись чужого владения, неподтверждённая старая запись, недоступный или повреждённый учёт MUST блокировать удаление существующей копии. Локальная запись claim и регистрация Git без общего доказательства не подтверждают владение.

#### Scenario: Другая Authority пытается занять ту же копию

- **WHEN** совместимая Authority запрашивает checkout, который пересекается с активным владением другой Authority в общем Git-репозитории
- **THEN** общий учёт отклоняет конфликтующий claim
- **AND** предпросмотр удаления сохраняет существующую копию, если обнаруживает конфликт владения

#### Scenario: У старой копии отсутствует подтверждение общего владения

- **WHEN** старая копия ещё существует, а запись общего учёта отсутствует или не подтверждает её владение
- **THEN** Authority показывает блокировку и сохраняет копию и историю эпика

### Requirement: Authority сохраняет ход подтверждённого удаления эпика

Authority SHALL связывать подтверждение с точной идентичностью Authority, эпика, списка Run, claim, записей общего учёта и состояния Git. При изменении любого существенного факта перед началом Authority MUST отказаться от удаления и потребовать новый предпросмотр. Для начатой операции Authority SHALL проверять оставшиеся объекты перед необратимым действием.

Authority SHALL сохранять неизменяемый утверждённый набор и фактический прогресс операции. Она SHALL защищать выбранные claim от повторной выдачи до завершения их cleanup. После подтверждения Authority SHALL освободить принадлежащие набору claim и удалить соответствующие рабочие копии через Git. Git MUST работать вне write-транзакции. Удалённые копии MUST отсутствовать в данных `git worktree list`. Authority SHALL удалить граф эпика и набор Run после проверки Git и claim. Удаление SHALL соблюдать действующие требования retention к audit, квитанциям, командным идентичностям и общим артефактам.

При прерывании Authority SHALL показывать выполненные действия, остаток и неподтверждённые исходы. Повтор SHALL продолжать ту же операцию в пределах подтверждённого набора. Изменившиеся условия у оставшегося объекта MUST блокировать действие над ним до нового явного подтверждения. Повтор завершённой команды SHALL возвращать записанный итог.

#### Scenario: Снимок истёк до выполнения

- **WHEN** после предпросмотра изменился состав Run, generation claim или состояние Git
- **THEN** прежнее подтверждение отклоняется без удаления

#### Scenario: Сбой после удаления части рабочих копий

- **WHEN** Git уже удалил одну рабочую копию, а до удаления второй выполнение прервалось
- **THEN** отчёт показывает удалённую копию и остаток
- **AND** повтор сверяет фактический результат и продолжает только исходную операцию

#### Scenario: После начала изменился оставшийся объект

- **WHEN** на оставшейся рабочей копии появляются локальные изменения или меняется её владелец
- **THEN** повтор сохраняет копию и показывает необходимость нового подтверждения

### Requirement: Полный сброс удаляет Authority целиком по договору сброса установки

Обычная очистка SHALL соблюдать собственные правила retention, включая сохранение audit и command receipts. Полный сброс SHALL применять договор `local-installation-reset` к явно подтверждённым Authority текущего пользователя. После завершения сброса их базы, audit и receipts MUST исчезнуть вместе с локальным состоянием. Невозможность доказать область или владение MUST блокировать удаление. Git и файловые операции MUST выполняться вне write-транзакции.

#### Scenario: Сброс удалил Authority

- **WHEN** владелец подтвердил и завершил полный сброс
- **THEN** прежний ID Run нельзя прочитать из удалённой Authority
- **AND** новая инициализация открывает пустое состояние с новой идентичностью
