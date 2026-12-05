# release-distribution Specification

## Purpose

Определяет безопасную публичную поставку Pri-Fly через GitHub Release,
установку без сборки из исходников и явное обновление установленного binary.

## Requirements

### Requirement: Поставка использует versioned release assets
Каждый поддержанный public build MUST публиковаться только как asset
семантически versioned, tagged GitHub Release репозитория `StenHigh/prifly`.
Release MUST содержать отдельный manifest с version, platform, archive
identity и digest, а также signature, проверяемую встроенным public key.
Подпись MUST вычисляться по RFC 8785 canonical bytes manifest, чтобы её мог
проверить внешний инструмент без воспроизведения сериализации Pri-Fly; на
переходный период Release MAY дополнительно публиковать прежнюю signature
form. `latest` разрешён только для обнаружения новейшего stable tagged Release
через постоянную ссылку `releases/latest/download`; branch, commit, workflow
artifact и произвольный URL MUST NOT быть источником bytes для updater.

#### Scenario: Latest Release указывает на корректный archive
- **WHEN** updater запрашивает обновление для своей OS и architecture
- **THEN** он выбирает только запись signed manifest из latest stable tagged
  Release и получает её named archive

#### Scenario: Manifest или archive подменён
- **WHEN** signature manifest не проходит или digest downloaded archive не
  совпадает с подписанным значением
- **THEN** installation отказывает без замены действующего binary

#### Scenario: Внешняя проверка подписи
- **WHEN** аудитор проверяет `release-manifest.json` и его canonical signature
  стандартным ed25519 инструментом
- **THEN** проверка проходит без исходного кода Pri-Fly

### Requirement: Release tag использует уже qualified source tree

Перед созданием protected release tag тот же source tree MUST пройти required
product gates: полный CI `verify` и `qualify` с race и полным e2e на точном
commit SHA этого tag. Локальное evidence, результат другого SHA, synthetic PR
merge либо название workflow без проверки его identity MUST NOT заменять эти
gates. Tag workflow MUST выполнять только owner-controlled сборку и
публикацию signed assets и MUST NOT повторять `verify` или `race`. Нативные
build/smoke проверки release assets, signing и environment approval сохраняются.

#### Scenario: Owner публикует проверенный tag

- **WHEN** owner создаёт protected semantic-version tag для source tree с успешными required gates
- **THEN** GitHub Actions запускает только release workflow без второго product test batch

#### Scenario: Новый commit содержит только документацию

- **WHEN** candidate SHA отличается от уже проверенного commit
- **THEN** требуются собственные успешные `verify` и `qualify`; совпадение Go исходников не переносит qualification между SHA

#### Scenario: Локальная проверка прошла

- **WHEN** локальный `ci-check` имеет пригодное evidence, но на candidate SHA отсутствует успешный CI gate
- **THEN** tag остаётся запрещён, пока соответствующий CI gate не выполнен

### Requirement: Credentials публикации разделены
Private signing key MUST быть secret environment `release`, доступным только
publication job после approve required reviewer владельца. Publisher
credential MUST быть job-scoped `GITHUB_TOKEN` с permission `contents: write`
только в этом job; остальные jobs release workflow MUST работать с
`contents: read` и без signing secret. Создание release tags MUST быть
ограничено ruleset владельца репозитория. Publication job MUST проверять
наличие signing key и public key до сборки assets и давать понятную
диагностику при отказе.

#### Scenario: Publisher credential отсутствует
- **WHEN** publication job запускается без signing key в environment или без
  permission `contents: write` у своего `GITHUB_TOKEN`
- **THEN** job отказывает до создания assets или GitHub Release

#### Scenario: Publisher credential не имеет прав protected tag
- **WHEN** tag создан вне ruleset владельца или required reviewer ещё не
  одобрил environment `release`
- **THEN** ничего не подписывается и не публикуется: workflow либо не
  запускается для такого tag, либо ждёт approve без частичной публикации

#### Scenario: Publisher credential совместим с protected tag
- **WHEN** owner одобряет environment для уже квалифицированного protected
  semantic-version tag
- **THEN** job создаёт GitHub Release только для этого tag с проверенной
  identity (`--verify-tag`) и не трогает другие releases

### Requirement: Первичная установка остаётся явной и непривилегированной
Repository MUST публиковать одну copyable `curl` command для first install.
Она MUST скачивать bootstrap в локальный temporary file перед исполнением,
ставить Pri-Fly только в user-writable каталог и не требовать `sudo`. Bootstrap
MUST скачивать release manifest того же Release и сверять SHA-256 archive с
записанным в нём до установки; несовпадение MUST завершаться отказом без
частичной установки. Bootstrap MUST не запускать project workflow, не менять
project authority и не менять shell profile без явного отдельного выбора.
Документация MUST явно назвать GitHub HTTPS Release asset trust boundary первой
установки; до работающего binary она MUST NOT обещать cryptographic
verification сильнее этого trust boundary.

#### Scenario: Пользователь запускает documented install command
- **WHEN** supported platform получает bootstrap из official GitHub Release
- **THEN** в пользовательском каталоге появляется executable `prifly`, а
  существующие project files и authority не меняются

#### Scenario: Пользователь не имеет прав на destination
- **WHEN** bootstrap не может записать в выбранный user directory
- **THEN** он сообщает точную причину и не оставляет частично установленный
  executable

#### Scenario: Digest archive не совпадает с manifest
- **WHEN** скачанный archive имеет другой SHA-256, чем manifest того же Release
- **THEN** bootstrap отказывает и не создаёт executable

### Requirement: Обновление выполняется только по явной команде
`prifly update` MUST быть явной user command и MAY выполнять сеть только во
время её вызова. Она MUST менять только binary, поставленный official
bootstrap, и MUST refuse source build, copied binary или installation без
receipt. Update MUST сохранять existing project authority, packages, locks,
Runs и configuration; отсутствие более новой stable version является успешным
read-only result.

#### Scenario: Source build запрашивает update
- **WHEN** binary был собран из repository, а не поставлен bootstrap
- **THEN** `prifly update` отказывает с diagnostic о supported install route и
  не изменяет files

#### Scenario: Новая версия отсутствует
- **WHEN** signed latest stable Release имеет ту же или более старую version
- **THEN** `prifly update` завершается успешно без network-derived mutation
  установленного binary

### Requirement: Замена binary является atomic и recoverable
Перед заменой updater MUST полностью проверить release manifest, signature,
platform и archive digest, записать replacement на том же filesystem и
атомарно заменить целевой binary только после successful validation. Ошибка,
interruption или incompatible platform MUST сохранять предыдущий исполнимый
binary. Updater MUST NOT обновлять себя автоматически; уже запущенный driver
сохраняет свои загруженные bytes, а subsequent invocation использует новый
binary.

#### Scenario: Скачивание прервано
- **WHEN** сеть или unpack завершается ошибкой до atomic replacement
- **THEN** предыдущая версия остаётся запускаемой, а temporary bytes не
  считаются installation

#### Scenario: Update вызван при активной работе
- **WHEN** другой local workflow driver уже запущен из этой installation
- **THEN** updater атомарно публикует новый binary только для subsequent
  invocations и не меняет bytes уже запущенного driver

### Requirement: Stable Release публикует точную supported platform matrix
Каждый public stable Release MUST содержать в одном signed release manifest
ровно по одному именованному archive для `linux/amd64` и `darwin/arm64`.
Каждый archive MUST содержать binary `prifly` для той же OS/architecture, а
GitHub Release MUST публиковать оба named assets. Installer и `prifly update`
MUST выбирать только archive, точно совпадающий с OS/architecture текущей
машины; отсутствие exact asset MUST завершаться отказом без fallback, сборки
из исходников или замены установленного binary.

#### Scenario: Apple Silicon macOS устанавливает и обновляет Pri-Fly
- **WHEN** installer или updater выполняется на `darwin/arm64` и latest stable
  manifest содержит корректный signed `darwin/arm64` asset
- **THEN** он выбирает только `prifly-darwin-arm64.tar.gz` и использует его по
  обычным правилам integrity проверки и atomic replacement

#### Scenario: Один из обязательных assets отсутствует
- **WHEN** release workflow пытается выпустить stable Release без
  `linux/amd64` либо `darwin/arm64` archive
- **THEN** выпуск отказывает до создания или изменения GitHub Release

#### Scenario: Неподдержанная архитектура запрашивает установку
- **WHEN** installer или updater выполняется на platform, которой нет в signed
  release manifest
- **THEN** он сообщает отсутствие exact release asset и не использует binary
  другой architecture

### Requirement: macOS release binary проходит native qualification
`darwin/arm64` archive MUST создаваться из binary, собранного и проверенного
на native Apple Silicon macOS runner — GitHub-hosted `macos-14` или более
новом arm64 runner — с теми же source tree и semantic release version, что и
`linux/amd64` asset. Release workflow MUST NOT представлять Linux cross-build
как qualified macOS binary.

#### Scenario: macOS runner недоступен
- **WHEN** tag workflow не может получить native `darwin/arm64` build
  artifact
- **THEN** release build отказывает и не публикует неполный signed manifest

#### Scenario: native macOS qualification проходит
- **WHEN** hosted Apple Silicon runner собрал release binary и выполнил
  required platform qualification
- **THEN** его exact binary становится единственным источником
  `darwin/arm64` archive в signed manifest

### Requirement: Проверки делятся на повседневные и предрелизные

Pull request SHALL проходить набор, выбранный по изменённым путям и зависимостям.
Push в рабочую ветку без PR не запускает полный CI. Push в `main` SHALL проходить
полный `verify`, если изменение затрагивает продукт или его влияние неизвестно.
Для изменений только в явно перечисленных обычных документах CI SHALL запускать
проверку документов. Документы, встроенные в продукт или читаемые тестами,
сохраняют проверки своих потребителей.

Ручной `verify` для кандидата SHALL запускать полный набор на точном SHA либо
использовать пригодный результат этого набора. Перед тегом MUST быть успешны
полный `verify` и `qualify` с race-детектором и полным e2e на этом SHA.
Состав обязательных проверок обеих платформ сохраняется. Быстрый результат PR
или проверки документов MUST NOT считаться полным релизным результатом.

#### Scenario: Обычный push

- **WHEN** разработчик отправляет коммит в рабочую ветку
- **THEN** CI выполняет затронутые проверки на открытом или обновлённом PR

#### Scenario: PR с изменением Go

- **WHEN** PR меняет Go-пакет с известными потребителями
- **THEN** CI проверяет этот пакет и его прямых и косвенных потребителей

#### Scenario: Изменилась обычная документация

- **WHEN** PR или push в `main` меняет только существующие обычные документы из явного списка
- **THEN** CI проверяет документы и пропускает дорогие тесты

#### Scenario: Выпуск без квалификации

- **WHEN** владелец просит выпустить тег на коммит без успешной квалификации
- **THEN** инструмент выпуска отказывает и называет недостающую проверку

#### Scenario: Проверка не потерялась

- **WHEN** готовится выпуск зафиксированного коммита
- **THEN** полный `verify` и `qualify` вместе исполняют все обязательные проверки до тега

### Requirement: Повторная подготовка релиза использует существующие CI результаты

Подготовка релиза SHALL сначала проверять текущие `verify` и `qualify` для
точного candidate SHA в том же repository и доверенном workflow. При пригодном
успехе она MUST ссылаться на выполненный batch вместо нового dispatch; при
queued/in-progress запуске MUST наблюдать его без второго batch. Отсутствие
успеха MUST NOT становиться pass. Неуспешный исход MUST быть назван и
предложен для явного retry, без бесконечного автоматического цикла.
Одновременные запросы той же проверки MUST предотвращать параллельный
дорогой batch и повторно оценивать результат перед новым исполнением.
Принудительный повтор MUST оставаться явным и наблюдаемым.

#### Scenario: Повторная команда после успешного qualify

- **WHEN** на том же candidate SHA уже завершены полный `verify` и полный `qualify`
- **THEN** подготовка показывает их run URLs и не запускает их заново

#### Scenario: Qualify ещё исполняется

- **WHEN** есть подходящий активный `qualify` на точном SHA
- **THEN** подготовка наблюдает его; timeout не становится успехом и не порождает второй dispatch

#### Scenario: Два запроса пришли одновременно

- **WHEN** один и тот же обязательный batch запрошен дважды на точном SHA
- **THEN** дорогая проверка выполняется последовательно; второй запрос использует подтверждённый успех первого либо честно сохраняет незавершённый или неуспешный исход

#### Scenario: Workflow зелёный, но обязательные проверки пропущены

- **WHEN** GitHub показывает успешную оболочку, но ни она, ни указанный исходный запуск не подтверждает весь обязательный batch на точном SHA
- **THEN** этот результат не допускает tag; skipped/cancelled/unknown не превращаются в qualification

#### Scenario: Candidate изменился перед dispatch

- **WHEN** ref уже указывает на другой SHA, чем подготовленный candidate
- **THEN** подготовка не принимает результат другого commit и не создаёт tag по прежнему предположению

### Requirement: Предрелизная квалификация подтверждает выполнение каждой обязательной группы

В каждом прямом запуске `qualify` GitHub Actions SHALL выполнять полный набор тестов с race-детектором, полный e2e и проверки совместимости. При разбиении набора на параллельные группы CI MUST проверять, что каждая проверка попадает ровно в одну группу этого набора.

Инструмент выпуска MUST принимать результат только при успехе всех обязательных групп и их проверок в одной попытке доверенного workflow на точном SHA выпуска. Состояния missing, skipped, cancelled и failed MUST приводить к отказу с указанием отсутствующего или неуспешного результата. Правила повторного использования применяются к полному подтверждённому результату.

#### Scenario: Все группы квалификации прошли

- **WHEN** каждая обязательная группа и её проверки прошли в одной попытке на точном SHA выпуска
- **THEN** инструмент выпуска принимает результат как успешный `qualify` для этого SHA

#### Scenario: Разбиение потеряло или продублировало проверку

- **WHEN** сравнение с полным набором обнаруживает пропущенный либо повторённый тест или e2e-сценарий
- **THEN** CI завершает проверку полноты с ошибкой и указывает найденное расхождение

#### Scenario: Успехи относятся к разным попыткам или коммитам

- **WHEN** успешные результаты отдельных групп относятся к разным попыткам или разным SHA
- **THEN** инструмент выпуска отклоняет неполный результат на SHA выпуска

#### Scenario: Обязательная группа не прошла

- **WHEN** общий workflow выглядит успешным, а обязательная группа или её проверка отсутствует, пропущена, отменена либо завершилась с ошибкой
- **THEN** инструмент выпуска отказывает и называет группу или проверку
