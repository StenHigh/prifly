<p align="center">
  <img src="assets/readme/logo.jpg" alt="Pri-Fly" width="220">
</p>

<h1 align="center">Pri-Fly</h1>

<p align="center">
  Движок устойчивых сценариев на Go: закрепляет сценарий и входы до запуска,
  ведёт честную историю решений и не повторяет действие с неизвестным исходом.
</p>

<p align="center">
  <a href="https://github.com/StenHigh/prifly/actions/workflows/verify.yml"><img src="https://github.com/StenHigh/prifly/actions/workflows/verify.yml/badge.svg" alt="verify"></a>
  <a href="https://github.com/StenHigh/prifly/releases"><img src="https://img.shields.io/github/v/release/StenHigh/prifly?label=release&amp;color=1f6feb" alt="release"></a>
  <img src="https://img.shields.io/badge/go-1.27-00ADD8?logo=go&amp;logoColor=white" alt="Go 1.27">
  <img src="https://img.shields.io/badge/platforms-linux%2Famd64%20%C2%B7%20darwin%2Farm64-4b5563" alt="linux/amd64 · darwin/arm64">
</p>

<p align="center">
  <a href="#быстрый-старт">Быстрый старт</a> ·
  <a href="#готовые-сценарии-из-git-репозиториев">Сценарии из репозиториев</a> ·
  <a href="#что-умеет-pri-fly">Возможности</a> ·
  <a href="#документация">Документация</a> ·
  <a href="https://github.com/StenHigh/prifly-workflows">Каталог сценариев</a> ·
  <a href="https://github.com/StenHigh/prifly-aif-workflows">AI Factory</a>
</p>

<p align="center">
  <img src="assets/readme/hero.jpg" alt="Ночная палуба: сценарии стартуют по команде, а вышка управления видит каждый запуск" width="100%">
</p>

## Что это

Pri-Fly управляет запуском работы, сохраняет решения и результаты, а также
помогает не повторить действие, исход которого неизвестен. Сценарий
описывается читаемым YAML и компилируется в неизменяемый контракт запуска;
локальная authority хранит историю Run, решения, receipts и evidence.

Это не обвязка вокруг конкретной модели или трекера задач. Pri-Fly не вызывает
LLM сам: ИИ, человек или обычная программа могут быть исполнителем шага с
явным контрактом. Готовые сценарии, например путь AI Factory, живут в
отдельных репозиториях и ставятся в проект через каталог.

## Быстрый старт

Установка не требует Go или прав администратора. Скопируйте одну команду в
обычный терминал:

```sh
(install_file="$(mktemp)" || exit; curl --fail --location --silent --show-error https://github.com/StenHigh/prifly/releases/latest/download/install.sh -o "$install_file" && sh "$install_file"; install_exit=$?; rm -f "$install_file"; exit "$install_exit")
```

Она сначала сохраняет bootstrap в локальный файл, а не передаёт ответ сети
напрямую в shell. Установщик скачивает `release-manifest.json` того же Release
и до установки сверяет SHA-256 скачанного архива: при несовпадении он
отказывается и не оставляет binary. Ключа на машине ещё нет, подпись проверить
нечем, поэтому доверие первой установки — это HTTPS до GitHub; последующий
`prifly update` уже проверяет подпись release перед заменой binary. Скрипт не меняет shell profile: если понадобится, он подскажет, как
добавить `~/.local/bin` в `PATH`.

Текущая public stable release matrix точно ограничена `linux/amd64` и
`darwin/arm64` (Apple Silicon). Другие архитектуры, включая `linux/arm64` и
Intel macOS, пока не поддерживаются. Для разработки и contributors остаётся
сборка из исходников: нужен Go версии из [go.mod](go.mod), а для полного набора
native tests также нужен C compiler. Установщик никогда не подменяет
отсутствующий asset сборкой из исходников.

```sh
git clone https://github.com/StenHigh/prifly.git
cd prifly
go build -o bin/prifly ./cmd/prifly
bin/prifly --help
```

Установленный через bootstrap binary обновляется только по явной команде:

```sh
prifly update
```

Она не обновляет workflows, `.prifly/`, authority или уже запущенные drivers.
Собранный из исходников и вручную скопированный binary намеренно откажет:
сначала нужна официальная установка.

Затем инициализируйте проект и посмотрите объявленные точки запуска:

```sh
prifly project init --repository .
prifly project workflows --repository . --json
```

Новый profile `/3` работает и в обычной папке: Git, ИИ и описание задачи не
нужны сами по себе. `init` не создаёт Git или AI folders; история хранится
отдельно, а machine-local пути — в ignored `.prifly/local.yaml`.

Путь `/3`, описанный здесь, доступен в public stable release начиная с 0.10.0:
собирать binary из checkout ради него не нужно.

Первый пример без ИИ — [CSV → проверка → отчёт](examples/workflows/csv-report/README.md).
Он показывает готовый YAML, настройку установленного Node.js и фактический
результат. Для собственного package порядок тот же:

```sh
prifly project local set --allow-executable worker=/absolute/path/to/worker
prifly project compile --package NAME --output ../NAME.package
prifly project questionnaire --launch NAME --prepare --input source=./input.csv --allow-execution --json
prifly project start --launch NAME --input source=./input.csv --allow-execution
```

`NAME`, имя программы и inputs берутся из вашего YAML. `--allow-executable`
разрешает локальную программу; `project local set --env NAME=VALUE` задаёт
окружение этой машины, а `--env-from NAME=env:VAR|file:/path|dotenv:/path:KEY`
объявляет, откуда значение читать в момент старта, — так пароль не попадает ни
в `local.yaml`, ни в состояние Run; `--allow-execution` подтверждает выбранные
programs, arguments и supporting files этого запуска. Compile ничего не
исполняет и не импортирует. Программа должна поддерживать существующий Pri-Fly
worker protocol — произвольный shell script не становится worker автоматически.
Рабочая папка шага не является sandbox: используйте доверенные программы.

`questionnaire` показывает объявленные вопросы; с `--prepare` — итог перед
стартом с теми же параметрами, которые получит `start`. Этот просмотр не
запускает программы и не создаёт Run. Чтобы стартовал именно просмотренный
вариант, добавьте к `start` `--expected-launch-digest` со значением
`review_digest` из итога. Изменились файлы, ответы или настройки программы —
нужно посмотреть новый итог. Прямой `start` также выводит итог до исполнения
в stderr, оставляя один окончательный JSON в stdout.

Известные вопросы шага можно предответить через `--runtime-answer ID=JSON`;
это необязательно. Анкета показывает, почему запуск может остановиться, но
не угадывает вопросы из текста skills и не обещает работу без остановок.
Выбранные ответы и аргументы программ видны владельцу в итогах; не храните
в них секреты. Содержимое входных файлов в итог не печатается, а окружение
программы называется по именам переменных, без значений.

Чтобы подключить ИИ, явно добавьте только нужный host:

```sh
prifly project runners add --host codex-app
# Альтернативы: codex-cli или claude-code; --host можно повторить.
```

То же можно сделать при fresh init через `--host`. Host-bound sources требуют
этот `--host` при compile, assisted шаги — при start. Git-запись через assisted
шаг требует explicit `--workspace worktree` или `checkout`; обычной обработке
файлов эти параметры не нужны. RunBrief передаётся, когда нужен объявленному
входу сценария, а не сочиняется для каждого Run. Общий `prifly-run` следует
выбранному YAML и не добавляет правила AI Factory. Уже установленные exact
инструкции обновляются командой `prifly project runners update`.
Как описать назначение launch, настроить необязательный совет и выбрать запуск —
в [руководстве выбора запуска](examples/authoring/launch-choice-guide.md).
Выбор не подтверждает подготовленный запуск и executable effects.
Проверенный итог с `--prepare` доступен профилю `/3`; `/2` сохраняет старый
запуск и не мигрирует автоматически. Проверки протокола не заменяют живое
наблюдение диалогов Codex/Claude; его статус указан в
[отдельном Claude follow-up](openspec/changes/verify-claude-launch-choice-ui/proposal.md)
со статусом `DEFERRED`.

Во время правок используйте `make check-fast`. Перед коммитом подготовьте
файлы и запустите `make check-commit`. Команда проверяет байты индекса и
выбирает тот же набор, что и PR.

- Корневой `README.md` и обычные `proposal.md`, `design.md`, `tasks.md` в активных
  OpenSpec changes проходят проверку Markdown и локальных ссылок.
- Известные входы запускают проверки затронутых пакетов и их потребителей.
- Неизвестные входы требуют полный `ci-check`. Это относится к конфигурации CI,
  зависимостям и скриптам проверки.

Справочник в `examples/`, схемы и нормативные спецификации имеют своих
потребителей. `make test-changed` показывает выбранные команды. Чтобы только
посмотреть выбор, используйте `python3 scripts/test-changed.py --dry-run`.
GitHub проверяет PR по затронутым входам. На push в `main` он выполняет
полный `verify` для изменений продукта и быструю проверку для обычных документов.
Результат PR или проверки документов нельзя использовать для тега.

Для явного полного локального прогона используйте helper.

```sh
make ci-check-once CHECK_CONTEXT=terminal
make ci-check-once CHECK_CONTEXT=terminal CHECK_FOR_COMMIT=1 CHECK_FORCE=1
```

`CHECK_CONTEXT` называет фактический профиль исполнения, например `terminal`
или `codex-app-authorized`; у sandbox и разрешённого запуска разные labels.
Label не выдаёт прав. Без него helper выполняет весь состав без reuse.
Локальное evidence действует в одном worktree не более 24 часов и требует
тех же bytes/modes, HEAD, toolchain и environment. Изменение документа тоже
инвалидирует его. Logs лежат в `.cache/verification/`; повреждённый log,
неполный результат или изменение входов во время проверки не дают cached pass.
Даже при reuse выполняются свежие `vuln-check` и `go mod verify`.
OpenSpec validation и `git diff --check` проверяются отдельно каждый раз.

Полный race/e2e выполняется в CI qualify перед релизом. Подготовка фиксирует
точный SHA и сначала находит existing checks:

```sh
python3 scripts/ensure-release-checks.py --sha COMMIT_SHA --ref main --wait
python3 scripts/tag-release.py vX.Y.Z --sha COMMIT_SHA --dry-run
```

`--wait` наблюдает ограниченный интервал (по умолчанию 60 секунд); pending
не является успехом. Завершённый failure требует явного `--force` для retry.
Force не разрешает tag до успешного нового batch. После перемещения `main`
команда с прежним SHA не запускает проверку нового candidate автоматически.
Для выпуска каждый SHA, включая коммит документации, требует собственных полных CI gates.
Локальные результаты не заменяют CI: tag проверяет непосредственно исполненные
verify/qualify jobs и шаги на том же SHA, а не display name или зелёную оболочку
с пропусками. `qualify` распределяет race-тесты CLI и runtime между отдельными
задачами. Группы e2e и проверки совместимости проверяют SHA и контрольную сумму
одного собранного бинария. Для выпуска должны пройти все обязательные задачи
в одной попытке. Тайминги race доступны в логах и артефактах задач. CI reuse
ограничен 24 часами; при известном изменении внешнего
контекста нужен свежий batch. Publication сохраняет native build/smoke, подпись
и отдельное owner approval, без повторного product test batch.


`make` использует локально настроенный Go toolchain. Если он расположен не в
`.tools/go`, передайте свой путь: `make check GO=/path/to/go`.

В этом репозитории установлен `aif-classic v1.57.0` (package `2.0.0`).
Для новой authority после `project init` отдельно установите `composition-contracts 1.2.0`
по [инструкции выбранного релиза](https://github.com/StenHigh/prifly-aif-workflows/blob/v1.57.0/contracts/README.md).
Импорт схем не выполняется автоматически при compile или start и не меняет закреплённые Runs.

## Готовые сценарии из Git-репозиториев

Проект с `.prifly/` может получить Project workflow folder из любого
Git-репозитория и из [каталога сценариев](https://github.com/StenHigh/prifly-workflows).
Сеть используется только этими явными командами; `init`, `project workflows`
и `project start` остаются offline.

```sh
prifly project workflows search                       # официальный каталог github.com/StenHigh/prifly-workflows
prifly project workflows add aif-classic              # запись каталога → .prifly/workflows/aif-classic
prifly project workflows add owner/repo --ref v1.2.0  # или любой Git URL; --path DIR, если сценариев несколько
prifly project workflows update aif-classic           # к exact commit того же ref; локальные правки — отказ
prifly project workflows remove aif-classic
```

`add` копирует только обычные файлы папки с marker
`prifly-project-workflow/1`, объявляет package и launch в `project.yaml` и
записывает `origin`: repository, path, ref, exact commit и digest дерева.
Ничего из репозитория не исполняется, package не seal-ится и не становится
trusted — это по-прежнему решение владельца при `project start`. Команда
сохраняет свой `extend.yaml` при `update`, а credentials берутся только из
credential helper или SSH пользователя, никогда из URL. Формат каталога —
[`workflow-catalog-authoring-reference.yaml`](examples/authoring/workflow-catalog-authoring-reference.yaml);
сценарии AI Factory — в
[`StenHigh/prifly-aif-workflows`](https://github.com/StenHigh/prifly-aif-workflows).

### Разные настройки одного сценария

Новые проекты уже используют `/3`. Для существующего `/2` и запуска разных
profiles или правок `extend.yaml` явно смените marker в `.prifly/project.yaml`:

```yaml
schema_version: prifly-project-profile/3
```

Остальные поля оставьте прежними. Если в файле подключена editor schema v2,
переключите её на [`project-profile-v3.schema.json`](schemas/authoring/project-profile-v3.schema.json).
`init`, `start` и обновление workflow не переводят существующий `/2` автоматически.

Для читаемых имён disposable worktree явно выберите профиль `/4` и
[`project-profile-v4.schema.json`](schemas/authoring/project-profile-v4.schema.json).
Общий `worktree_naming` связывает шаблон с константами и declared JSON inputs;
[полный пример](examples/workflows/named-worktree/README.md) показывает prepare,
передачу данных задачи и suffix при коллизиях. Claim ID и имена существующих
рабочих копий сохраняются. Без блока действует прежний hash naming.
В `/2` прежняя версия с другими bytes по-прежнему отвергается как конфликт.

В `/3` compiler сохраняет авторские версии в YAML, но выпускает для package и
его компонентов точные версии сборки `0.0.0-b1.…`. Выбранный profile, настройки
и содержимое файлов определяют сборку: одинаковые входы дают те же ссылки,
разные варианты могут сосуществовать. Прежние Runs продолжают использовать
свои закреплённые определения. `build-provenance.json` внутри sealed package
связывает авторские версии с точными compiled refs; это данные о сборке, не
подпись и не разрешение доверять новому варианту. Для ссылки из другого
package используйте полный compiled ref из результата компиляции: авторское
`ID@version` не означает «последний вариант».

Для `/3` JSON-ответы `project-compile/2` и `project-start/3` показывают
`author_package` (авторские ID/version) и `build_key` рядом с `package`
(точный compiled ref). У `/2` прежние версии ответов и поля не меняются.

В `/3` `hosts` можно опустить или оставить только нужные. `/2` сохраняет
прежние требования: Git, все три host roots, explicit `--host`, обязательный
`--brief` и default worktree. Clone/copy bootstrap не переписывает shared YAML
и сохранённые host runners; обновление runners остаётся явной командой
`prifly project runners update`.

## Что умеет Pri-Fly

| | |
|---|---|
| **Закрепляет до запуска** | точные версии сценария, входов и компонентов; alias, branch или URL разрешаются только до lock |
| **Ведёт локальную authority** | история Run, решения, receipts и evidence на вашей машине, вне репозитория |
| **Различает исходы** | успешный, неудачный и неопределённый; повтор не считается безопасным по умолчанию, а неопределённое обязательство закрывает владелец явной командой |
| **Читаемый YAML** | сценарии, шаги, схемы и контексты компилируются в неизменяемый контракт запуска |
| **Решения Run** | объявленные preflight-вопросы видны до старта, а runtime-вопросы сохраняются и ждут ответа через Decision Bridge |
| **Параллельные Run** | несколько задач одной ветки идут рядом: каждый Run берёт собственный worktree и собственную ветку, и claim конфликтует по рабочему дереву, а не по репозиторию — поэтому `checkout` занимает дерево репозитория один |
| **Независимость** | не привязан к AI Factory, GitLab, GitHub, Jira или провайдеру модели |

Точные границы реализованного, roadmap и контрактов — не в README, а в
OpenSpec.

## Pri-Fly Light

В этой сборке добавлен отдельный read-only обзор native задач и результатов
ревью (контракты `Light /1`; до публикации релиза — unreleased). Полный monitor
сохраняет прежний default. Light запускается отдельным listener:

```sh
prifly monitor --ui light --addr 127.0.0.1:7782 \
  --full-monitor-url http://127.0.0.1:7777/
# При proxy prefix добавьте --base-path /light/
# Для typed phase/review: --light-projection /path/to/light-projection.json
```

На первом экране — очередь до Run, работа, ожидания и результаты. Continue
остаётся в одной native task; самостоятельные Runs помечены fallback.
Успех Run не завершает задачу и не обещает merge/deploy. Без optional mapping
видны actual stages/причины и «нет данных» для неизвестного review. Источники
ревью, candidate/round и gate доступны в подробностях.

По умолчанию используются зарегистрированные authorities без обхода файловой
системы. Light имеет собственные read-only API/assets, не подключает maintenance
и не запускает работу. Loopback/Host guards сохраняются. Для удалённого просмотра
нужен прежний authenticated proxy, переписывающий upstream Host; домены не
заданы в Core. `--full-monitor-url` за proxy задаётся явно. Откат — отключить
только Light listener/route. [Настройка, поля mapping и ограничения](examples/authoring/light-guide.md).
Production rollout и released qualification E6 ещё требуют отдельной приёмки.

## Локальный монитор прогонов

При создании первого Run CLI запускает фоновый монитор на
[localhost:7777](http://127.0.0.1:7777). Браузер автоматически не открывается.
Для запуска вручную, в том числе без нового Run:

```sh
prifly monitor
# Дополнительно поискать authority в каталогах, которые никто не регистрировал (macOS/Linux):
prifly monitor --addr 127.0.0.1:7781 --scan-root '/path/to/projects:/path/to/history'
```

Монитор объединяет сохранившиеся Run текущего пользователя ОС из разных
проектов и worktree. Всё, что Pri-Fly держит для пользователя, лежит в
`~/.prifly/`: реестр `monitor/sources` — только пути к authority, сами Run и
артефакты остаются на месте; `authorities/` — authority проектов, созданных без
явного `--state-root`. Каждый `init` и `project init` регистрирует созданный
authority, и монитор показывает **только зарегистрированные**: обход диска не
выполняется, пока его не попросят через `--scan-root`. Удалить все локальные
запуски, созданные по умолчанию, — значит удалить `~/.prifly`; authority,
созданный по явному пути, остаётся там, где его создали, и виден через реестр.
Область, прогресс и ошибки поиска видны в интерфейсе. Недоступный источник
не скрывает остальные; удалённые данные монитор не восстанавливает.

Доступны поиск и страницы без общего лимита в 200 Run, фильтры, схема
закреплённого workflow, дерево фактических исполнений, переданное задание,
контекст, результаты, проверки, решения и журнал Pri-Fly. Изменения файлов
показываются только по сохранённым входному и выходному деревьям, без diff.
Неизвестные метрики обозначаются явно; суммы разных источников не складываются.
Переписка агентов, вызовы их инструментов и shell-вывод пока не подключены.

В поле «Вид» доступна «Доска Runs»: работа и готовые стадии, ожидание
ответа/хоста/сигнала, ресурса, остановка/неопределённость, завершённые Run и
неизвестная причина. Карточка показывает все активные ветви и причины из
одного чтения authority. Выдача задания без записанного принятия хостом не
считается начатой работой; внешняя активность агента не измеряется.

Каждое продолжение остаётся самостоятельной карточкой со своим исходом и
записанной связью с источником. Одинаковые названия не объединяют Runs.
Счётчики колонок относятся к текущей странице; поиск и фильтры охватывают всю
прочитанную историю. Ссылки открывают схему, результаты/решения и журнал;
возврат сохраняет вид, фильтры, страницу и прокрутку. При ошибке чтения source
его прежние карточки помечены устаревшими; успешное чтение пустого source
убирает их. Отсутствие сохранённого названия или связи обозначается явно.

Монитор слушает только loopback. Выбор Run открывает отдельный экран;
возврат сохраняет фильтры, страницу и позицию списка. В разделе размеров
показываются занятые блоки каждого найденного authority и общий итог,
артефакты, доступное место на диске корня и ошибки измерения. Пересчёт идёт
фоном раз в 30 секунд; inode не дублируются, APFS clones/snapshots могут
разделять блоки, поэтому это не точная оценка физического освобождения.

Из панели можно удалить окончательно завершённый Run или очистить завершённые
Run одного хранилища. Сначала показывается полный список и объём кандидатов,
затем требуется подтверждение. Изменившийся план отвергается сервером.
Pending/uncertain executions, unresolved effects, claims и зависимые источники
защищены. Неиспользуемые артефакты и служебные workspace удаляются; настройки,
пакеты, независимые imports, общие bytes, audit и receipts сохраняются.
Внешние репозитории и цели symlink не удаляются. После удаления выполняется
VACUUM; для него нужно дополнительное место, ошибка возвращается отдельно.

Обслуживание требует эксклюзивного доступа: открытый CLI/driver блокирует
очистку до закрытия, его работа не прерывается. Перед очисткой обновите все
клиенты authority и закройте старые процессы: старые writers не участвуют в
новом кооперативном lock protocol. Удаление необратимо и не очищает backup.
Ошибка автозапуска выводится отдельно в stderr и не останавливает исполнение.
Диагностика фонового сервера — `Pri-Fly/monitor/server.log` в пользовательском
config-каталоге. Срез добавлен в исходники; это не заявление о новом release.

## Документация

| Нужно узнать | Где смотреть |
|---|---|
| Запускать и обслуживать Pri-Fly без поиска по исходникам | [Эксплуатационный справочник](examples/operations/index.md) |
| Какое правило менять | [Карта источников](openspec/SOURCE-OF-TRUTH.md) |
| Модель продукта и поведение сценариев | [OpenSpec capabilities](openspec/specs/) |
| Текущий объём и порядок работы | [Delivery roadmap](openspec/specs/delivery-roadmap/spec.md) |
| Поставка, установка и обновление | [Release distribution](openspec/specs/release-distribution/spec.md) |
| Термины Pri-Fly и Go/JSON-соответствия | [Словарь](openspec/specs/specification-governance/terms.md) |
| YAML authoring и пакеты | [Workflow and context](openspec/specs/workflow-and-context/spec.md) |
| Решения Run и Decision Bridge | [Run decisions](openspec/specs/run-decisions/spec.md) |
| Публичные JSON contracts | [Published contracts](openspec/specs/published-contracts/spec.md) |
| Примеры и справочники YAML | [examples/](examples/README.md) |
| Как описать и выбрать запуск | [Руководство выбора запуска](examples/authoring/launch-choice-guide.md) |
| Как задать проектный предел описания до prepare/start | [Параметры сборки и полный пример](examples/authoring/compile-parameters-guide.md) |
| Как объявить вопросы до старта и во время Run | [Справочник решений Run](examples/authoring/run-decision-authoring-reference.yaml) |
| Как продолжить, возобновить или восстановить Run | [Руководство продолжения](examples/authoring/continuation-guide.md) |
| Как читать прогресс программы | [Диагностика прогресса](examples/troubleshooting.md#монитор-пишет-прогресс-не-сообщается-у-долгой-программы) |
| Как открыть stdout/stderr программы | [Диагностика вывода](examples/troubleshooting.md#stdout_limit--stderr_limit-у-программы-которая-много-пишет) |
| Виден отказ или странное поведение прогона | [Указатель по симптомам](examples/troubleshooting.md) |
| Исчерпан storage budget существующего Run | [Read-only status и reviewed повышение](examples/authoring/storage-recovery-guide.md) |
| Сообщить о проблеме безопасности | [Security policy](SECURITY.md) |

## Как развивать спецификацию

Нормативные изменения Pri-Fly ведутся через OpenSpec. Откройте карту
источников, выберите capability и создайте change с proposal, requirements,
design и tasks. OpenSpec — инструмент разработки этого репозитория, а не часть
поставляемого binary или формат пользовательского YAML.

```sh
npm install -g @fission-ai/openspec@1.11.0
openspec new change my-change
openspec validate my-change --strict
```

Правила для агентов и contributors находятся в
[governance](openspec/specs/specification-governance/spec.md).

Локальная очередь задач включается только явными `project queue` командами:
`add --input TASK.json --command-id ID`, `list`, `show --task-id ID`,
`claim-next --owner SESSION --command-id ID`, `update`, `release`, `complete`
и `reconcile`. Захват сохраняет request и владельца; выбор launch и typed inputs
проходит обычные questionnaire/prepare/review. Все четыре selection flags и
минимальные версии показаны в [справочнике профиля](examples/authoring/project-profile-authoring-reference.yaml).
`complete` означает локальное завершение обработки. Неизвестный dispatch требует
явного reconcile; таймер или повтор команды не разрешает второй запуск.
