# run-decisions Specification

## Purpose

Каталог решений даёт package автору способ заранее объявить человеческий выбор
для одного Run, сохранить его происхождение и не позволить отсутствию человека
стать неявным разрешением или изменением задачи.

## Requirements

### Requirement: Каталог решений является явным sealed контрактом Run
Project workflow package MUST объявлять каждое поддерживаемое решение через
stable ID, вопрос, конечное множество или schema ответов, область действия,
допустимый default/recommendation и правило автоматического выбора. Compiler
MUST validate-ить каталог вместе с выбранным package profile и включать exact
definition в sealed Run inputs. Он MUST NOT извлекать решение из prose skill,
создавать новое решение по имени step или разрешать неизвестный ID.

Каталог MUST объявлять обязательность только там, где она enforced. Ответ на
решение фазы `preflight` MUST требоваться до старта Run. Решение фазы
`runtime` MUST NOT объявляться обязательным: authority не может обязать
executor поднять запрос и принимает отчёт без него, поэтому такая пометка
обещала бы gate, которого нет. Compiler MUST отказывать такому каталогу до
sealing.

#### Scenario: Package объявляет выбор уровня планирования
- **WHEN** workflow package объявляет решения `plan_profile` со значениями
  `fast`, `full` и `ultra`
- **THEN** предзапусковая форма показывает только эти значения и sealed Run
  сохраняет exact catalog definition

#### Scenario: Milestone зависит от выбора linkage
- **WHEN** package объявляет `roadmap_milestone` с predicate
  `roadmap_linkage = "link"`
- **THEN** questionnaire показывает milestone только после exact выбранного
  linkage value, а predicate не создаёт stage, route или permission

#### Scenario: В authoring source есть неописанный вопрос
- **WHEN** compiler встречает ссылку на absent decision ID
- **THEN** он отказывает до sealing и не создаёт Run

#### Scenario: Runtime-решение объявлено обязательным
- **WHEN** каталог помечает решение фазы `runtime` как required
- **THEN** compiler отказывает до sealing и называет, что обязательность
  доступна только фазе `preflight`

### Requirement: Решение package profile выбирается для каждого Run до compilation
Выбор profile MUST быть explicit per-Run launch value и происходить до
compilation, validation и sealing package. Project configuration MAY задать
reviewed default, но MUST NOT быть изменена для разового выбора разработчика.
Explicit launch value MUST быть одним из profiles выбранного package; Run MUST
record selected value and its source. Один profile MUST NOT silently заменить
другой после sealing.

#### Scenario: Разработчик запускает Full после прежнего Fast Run
- **WHEN** пользователь выбирает `full` для нового запуска того же tracked
  package, в котором project default равен `fast`
- **THEN** compiler seal-ит Full definition для нового Run, а tracked project
  configuration и предыдущий Fast Run не изменяются

#### Scenario: Передан неизвестный profile
- **WHEN** launch получает profile, которого нет в package catalog
- **THEN** launch возвращает typed validation diagnostic до package registration
  и Run creation

### Requirement: Политика отсутствия человека ограничена объявленным выбором
Attended Run MUST получить ответ владельца для каждого обязательного решения,
не имеющего явного сохранённого значения. Autonomous Run MUST применять только
тот default или recommendation, для которого catalog явно разрешает automatic
selection и владелец выбрал соответствующую policy при запуске. Необъявленное,
scope-changing, approval-like либо запрещённое catalog решение MUST перевести
Run в ожидание, если владелец не запечатал ответ на него при запуске; модель
MUST NOT выбрать его вместо человека. Термин
`unattended` MUST использоваться только для profile, в котором такой ожидания
не требуется по sealed catalog и policy.

Launch MUST принимать typed ответ владельца на объявленное решение фазы
`runtime` и запечатывать его в decision sheet. Значение MUST проверяться против
объявленных choices или value schema при запуске, а не при запросе. Когда мост
получает request на решение с запечатанным ответом, Run MUST применить ровно
это значение, продолжить ту же доставку и записать источником `actor`, а не
policy. Источник `actor` MUST означать происхождение ответа, а не доказанное
присутствие отдельного человека: при общем OS principal local owner и агент
неотличимы.

Launch под autonomous policy MUST объявлять до первого dispatch, какие
объявленные runtime-решения, применимые к выбранному profile, эта политика
взять не сможет и на которые владелец не запечатал ответ, и MUST называть для
каждого причину из sealed catalog: не разрешён automatic selection,
чувствительность выше ordinary, либо отсутствует recommendation. Решение с
запечатанным ответом MUST NOT попадать в перечень: оно Run не остановит. Перечень MUST быть отчётом, а не отказом: решение MAY так и не
быть запрошено, и launch MUST NOT отказывать из-за его наличия. Пустой перечень
MUST означать, что ни одно применимое runtime-решение не остановит Run
из-за отсутствия человека.

#### Scenario: Autonomous Run встречает новый вопрос
- **WHEN** step возвращает decision request с ID, которого нет в sealed catalog
- **THEN** Run сохраняет wait reason и не продолжает step с ответом модели

#### Scenario: Автоматический default разрешён владельцем
- **WHEN** autonomous policy разрешает catalog entry с non-scope-changing
  recommended value
- **THEN** Run использует ровно объявленное значение и записывает, что его
  источником была policy, а не человеческим ответом

#### Scenario: Владелец запускает autonomous Run со scope-changing решением
- **WHEN** он запускает Run под autonomous policy, а sealed catalog объявляет
  применимое runtime-решение со `sensitivity` выше `ordinary`
- **THEN** launch создаёт Run и называет это решение с его причиной, вместо
  того чтобы отказать или молча дойти до ожидания посреди работы

#### Scenario: Владелец отвечает на runtime-решение перед уходом
- **WHEN** он запечатывает при запуске ответ на объявленное runtime-решение со
  `sensitivity` выше `ordinary`, а шаг позже поднимает по нему request
- **THEN** Run применяет ровно это значение, не переходит в ожидание и
  записывает источником `actor`

#### Scenario: Запечатанный ответ не проходит объявленную проверку
- **WHEN** владелец запечатывает значение, которого нет среди объявленных
  choices решения
- **THEN** launch отказывает до создания Run, а не посреди работы

### Requirement: Общая анкета не подменяет runtime request
Предзапусковая форма SHALL показывать объявленные и применимые к profile
runtime decisions вместе с preflight, сохраняя различие фаз. Владелец MAY
запечатать typed runtime answer заранее, но отсутствие такого ответа MUST NOT
само по себе запрещать attended/autonomous launch: runtime request может не
возникнуть. Для условия, зависящего от ещё неизвестного runtime value, форма
MUST показывать условность, не угадывать значение и не обещать отсутствие
ожидания. Необъявленные native skill questions MUST NOT считаться перехваченными
или покрытыми анкетой.

#### Scenario: Runtime вопрос не возник
- **WHEN** владелец оставил optional runtime answer пустым, а step не поднял request
- **THEN** workflow не останавливается ради этого вопроса и не фабрикует ответ

#### Scenario: Skill задаёт неописанный вопрос
- **WHEN** host встречает вопрос, отсутствующий в sealed catalog/bridge
- **THEN** он сообщает ограничение и запрашивает решение, не применяет скрытый
  ответ модели и не выдаёт этот путь за квалифицированный unattended

### Requirement: Журнал решений остаётся читаемым и отличает источник ответа
Run MUST хранить immutable record каждого presented, answered, defaulted,
rejected или pending decision: catalog/definition digest, stable ID, allowed
values/schema, selected value when present, actor or policy source, time and
applicable scope. До первого dispatch пользователь MUST увидеть итог known
решений; terminal report MUST включать полный decision ledger. Decision record
MUST NOT стать Grant, Approval или заменой ActionIntent.

#### Scenario: Пользователь возвращается к завершённому Run
- **WHEN** он читает terminal report
- **THEN** он видит выбранный package profile и все автоматические/ручные
  ответы с их источником, не предполагая, что они были его личным выбором

### Requirement: Источник ответа не обещает разделения local owner и агента
UI, runner и документация SHALL отличать actor/policy provenance от
технического доказательства присутствия человека. При общем OS principal
local-owner profile MUST NOT обещать изоляцию агентского ответа от ответа
владельца. Scope-changing и approval-like decisions MUST NOT становиться
ordinary ради автономного запуска; прежние admission/approval boundaries
сохраняются. Более сильная аутентификация требует отдельного qualified contract.

#### Scenario: Агент использует тот же local owner account
- **WHEN** decision ledger называет actor
- **THEN** интерфейс не утверждает, что это технически доказанный ответ человека

### Requirement: Universal Decision Bridge не зависит от package или skill
Core MUST предоставлять один versioned Decision Bridge для compatible executor
и host: executor объявляет поддержку и посылает typed `DecisionRequest`, host
читает pending request и возвращает typed `DecisionAnswer`. Bridge MUST NOT
содержать имя package, skill, provider или model и MUST NOT пытаться
перехватывать native chat question, который executor не отправил через
protocol. Несовместимый executor MAY использовать preflight catalog, но MUST
получить explicit unsupported result до admission runtime decision.

#### Scenario: Два разных package используют один bridge
- **WHEN** compatible executor двух package отправляет declared runtime
  decision request
- **THEN** host и Core обрабатывают оба через одинаковые versioned DTO без
  per-package Core adapter

#### Scenario: Чужой skill открывает свой native dialog
- **WHEN** skill вызывает native question tool, не отправляя DecisionRequest
- **THEN** Pri-Fly не записывает ложный decision record и не заявляет, что
  universal bridge получил этот ответ

#### Scenario: Package adapter заменяет известный native вопрос
- **WHEN** primary pinned context package описывает exact runtime ID и вызывает
  Universal Decision Bridge до native question tool
- **THEN** Pri-Fly сохраняет typed request, ждёт answer и redelivers тот же
  Attempt с declared session-context value; supporting upstream skill остаётся
  pinned, а его прочие native dialogs не получают ложный decision record

### Requirement: Объявленное ожидание человека не расходует рабочий срок
В новом timed session contract принятый runtime DecisionRequest MUST
приостановить расходование остатка активного срока своей Attempt. Ожидание
MUST быть бессрочным, если автор не закрепил отдельный конечный timeout.
Ответ после дней или недель такого ожидания MUST оставаться допустимым при
валидных identity, value и текущих условиях; ожидание само не создаёт ответ.
Просроченная активная доставка MUST NOT открывать вопрос для восстановления
уже исчерпанного срока. Preanswer и automatic choice MUST NOT создавать
фиктивную паузу либо возвращать ранее потраченное время.

После ответа MUST сохраняться прежние Run, Attempt и исходные inputs;
продолжение расходует только оставшийся рабочий срок. Необъявленный native
chat question MUST NOT приостанавливать бюджет автоматически. Текущие
источники — `openspec/specs/run-decisions/`; legacy absolute deadlines не
превращаются в новый pause-aware contract при чтении или обновлении binary.

#### Scenario: Ответ после двух недель
- **WHEN** до вопроса потрачены 10 минут из часа, срока ожидания нет, а ответ
  приходит через две недели и после restart
- **THEN** тот же Run сохраняет ответ, и после разрешённой доставки той же
  Attempt остаётся 50 минут, а не полный час и не отрицательный срок

#### Scenario: Автор ограничил ожидание
- **WHEN** ответ поступает на или после закреплённой границы ожидания
- **THEN** он не вызывает новую доставку или successor; видны истечение,
  сохранённый вопрос и безопасный путь recovery

### Requirement: Запись ответа отделена от права снова исполнять работу
При допустимом вопросе и действующем праве ответить Core MUST сохранять typed
выбор один раз. Ответ MUST NOT сам выдавать новый execution slot, снимать
Stop, продлевать Grant/Approval/lease или восстанавливать revoked resource.
До повторной доставки MUST быть заново проверен текущий допуск. Если места
или допуска пока нет, записанный ответ MUST оставаться видимым без повторного
вопроса, а рабочий срок MUST не расходоваться во время ожидания допуска.

Отмена MUST инвалидировать pending request и возможность его позднего
продолжения без выдуманного ответа. Истечение и отмена MUST сохранять историю
вопроса с причиной закрытия, не повышать её до успешного результата шага.

#### Scenario: Пока человек отвечал, место занял другой Run
- **WHEN** ответ принят, но execution capacity полностью занята
- **THEN** ответ сохранён, новая задача хосту не выдана, и после обычного
  разрешённого продвижения вопрос не повторяется

#### Scenario: Отмена конкурирует с ответом
- **WHEN** cancel и answer адресованы одному ещё открытому вопросу
- **THEN** сериализация оставляет согласованную историю; после принятой отмены
  ни поздний ответ, ни сохранённый ранее ответ не допускают новую доставку

### Requirement: Ответ на решение package profile доступен шагу
Ответ на объявленное решение с destination `package_profile` MUST быть доступен
шагу тем же чтением, что и остальные объявленные ответы, либо задание MUST явно
называть канал, по которому этот ответ приходит. Инструкция «прочитать
объявленные ответы» MUST NOT терять ответ, который владелец дал.

#### Scenario: Шаг читает объявленные ответы
- **WHEN** шаг получает задание Run, у которого решение о profile отвечено
- **THEN** ответ на profile либо присутствует среди прочитанных ответов, либо
  задание называет отдельный канал, из которого его следует прочесть

### Requirement: Шаг сообщает вопросы, на которые ответил
В Run, запечатанном на версии состояния, которая это записывает, отчёт каждой assisted-сессии MUST нести список вопросов, возникших у шага за Attempt, с ответом и основанием каждого ответа: объявленное решение Run, названный вход шага, переданные инструкции, человек в сессии или собственное суждение исполнителя. Пустой список SHALL означать заявление «вопросов не было», а отсутствие списка MUST отклонять отчёт с кодом, называющим, что прислать. Основание «решение» MUST ссылаться на решение из каталога Run — по его id или по ключу `decision_context`, под которым ответ передан Attempt, и SHALL храниться под id каталога; основание «вход» — на вход шага. Запись MUST храниться отдельно от журнала решений, MUST NOT становиться DecisionRecord, Approval или доказательством присутствия человека и MUST оставаться доступной для чтения после завершения Run.

#### Scenario: Навык спросил в чате, агент ответил по handoff
- **WHEN** навык шага задал вопрос native-диалогом, и агент ответил на него сведениями из входа `handoff`
- **THEN** Attempt хранит вопрос, ответ и основание «вход `handoff`», а журнал решений не получает новой записи

#### Scenario: Ответ из запечатанного решения
- **WHEN** агент ответил на вопрос навыка ответом объявленного решения из `decision_context`
- **THEN** запись называет это решение по id, и отчёт с id, которого нет в каталоге Run, отклоняется

#### Scenario: Вопросов не было
- **WHEN** шаг отработал без вопросов
- **THEN** отчёт несёт пустой список, и чтение Run говорит «вопросов не было», а не «не записано»

#### Scenario: Run, запечатанный раньше
- **WHEN** отчёт приходит для Run на более ранней версии состояния
- **THEN** список не требуется, а чтение говорит, что вопросы в этом Run не записывались

### Requirement: A choice reads the scoped runtime decision record

Core SHALL resolve a runtime decision operand only from the sealed catalogue and the newest matching ledger record of the accepted Attempt for the declared step in the same Run and workflow invocation. A missing, pending, closed, inapplicable or stale answer supplies no value. A worker output cannot supply this operand.

#### Scenario: The worker echoes a different answer

- **WHEN** the accepted Attempt has a recorded false answer and its output says true
- **THEN** a choice comparing the decision with true takes its declared false route
- **AND** a recorded true selects the declared true route under normal admission

#### Scenario: A prior answer has a different scope

- **WHEN** only another invocation, Run or superseded Attempt has an answer
- **THEN** equality yields unknown and the choice uses its unknown handler or fails with condition_unknown

#### Scenario: The same attempt asks twice

- **WHEN** the accepted Attempt asks the same applicable decision more than once
- **THEN** Core uses the newest matching ledger record in that Attempt
- **AND** a pending or closed record supplies no value even when an older record contains an answer
