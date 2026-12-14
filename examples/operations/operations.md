[Индекс](index.md) · [Наблюдение](observability.md) · [Диагностика](troubleshooting.md)

# Очередь, ресурсы и хранение

## Локальная очередь задач

Queue включается только явным `project queue`; это не фоновый scheduler.
TaskInput bytes, revision, owner и generation относятся к конкретной заявке.
Claim-next сохраняет владение заявкой, но не выбирает launch и не начинает Run.

```sh
"$PRIFLY_BIN" project queue add --repository "$repository" --input TASK.json --priority 0 --command-id ADD_ID --json
"$PRIFLY_BIN" project queue list --repository "$repository" --json
"$PRIFLY_BIN" project queue claim-next --repository "$repository" --owner SESSION --command-id CLAIM_ID --json
"$PRIFLY_BIN" project queue show --repository "$repository" --task-id TASK_ID --json
```

При selection передавайте все четыре значения из текущего queue record:
`--task-id`, `--task-owner`, `--task-revision`, `--task-claim-generation`.
Частичная selection отказывается. Не берите generation из другого task или прежнего owner.
Questionnaire/prepare/start связывают выбранный task с reviewed запуском обычным путём.
Не заменяйте `request_bytes` пересказом и не добавляйте необъявленный task port.

```sh
"$PRIFLY_BIN" project queue update --repository "$repository" --input UPDATED_TASK.json \
  --task-id TASK_ID --task-owner SESSION --task-revision N --task-claim-generation G \
  --priority 1 --command-id UPDATE_ID --json
"$PRIFLY_BIN" project queue complete --repository "$repository" \
  --task-id TASK_ID --task-owner SESSION --task-revision N --task-claim-generation G \
  --reason TEXT --command-id COMPLETE_ID --json
```

`release` использует ту же selection и reason, возвращая владение по контракту.
`complete` означает локальное завершение обработки, а не обещание merge/deploy.
При неизвестном dispatch используйте `show`, receipt и explicit `reconcile --intent-id ID --resolution not_started|effects_resolved`.
Resolution выбирается по recorded phase и проверенным фактам. Не повторяйте dispatch из-за таймера или потерянного ответа.
Все queue mutations требуют stable `--command-id`; list/show остаются reads.

## Capacity и exclusive resources

```sh
"$PRIFLY_BIN" --project "$authority_root" capacity show --json
"$PRIFLY_BIN" --project "$authority_root" capacity set --capacity N --reason TEXT --json
```

Действует меньшее из machine и workflow limits. Capacity разрешает число Attempt, а не даёт право на extra effects.
Project `resources` задаёт named resource, limit и корневые стадии; root call держит ресурс вместе с descendants.
Machine-local limit может дополнительно ограничить resource.
`resource_busy` называет holder Run; ничего нового не исполнилось.
Сообщите holder, дождитесь его settlement и drive тот же Run. Не поднимайте limit самостоятельно ради продолжения.
Capacity conflict, resource wait и claim conflict — разные причины.

<a id="test-offload"></a>

## Допуск тяжёлых тестов

Проверьте capability `test_offload_admission`. Автор проекта объявляет тестовую
программу через `resources.heavy.offload_stages` в `extend.yaml`.
У выбранной корневой стадии должен быть программный шаг с эффектом
`external_write` и `retry_class: reconcile_required`.

В `.prifly/local.yaml` можно указать `test_offload_profile`. Это абсолютный путь
к JSON-файлу вне репозитория и authority. Без профиля Core использует локальный
маршрут. Исполнитель Go из этого репозитория требует профиль с утверждённым
снимком также для локального запуска. При запуске через очередь Core возвращает
`unsupported_test_offload` до создания Run. Схема `project-start/4` не поддерживает `core-read/47`.

Для композиции с `offload_stages` проверяйте ответ `project start` по схеме
[`ProjectStartV12`](../../schemas/core/test-offload.schema.json). Ответ содержит `core-read/47`.
Версия `launch_summary` зависит от режима запуска.

Ниже показан профиль поддельного CLI. Замените значения `snapshot` данными утверждённого манифеста.

```json
{
  "snapshot": {
    "revision": "01d31c845a388f31893639983266798ad87c9931",
    "sha256": "2d05b15b16005146fdf8451325131305b9a5e7c91a3e28b66bf9487d395ad9e5",
    "suite": "go-smoke"
  },
  "max_load_percent": 90,
  "min_available_memory_mib": 1024,
  "providers": [
    {
      "name": "colab",
      "profile": "cpu",
      "cli": "/opt/prifly/test-provider",
      "version": "v1",
      "auth_ref": "pilot",
      "timeout_seconds": 1200,
      "budget_milliunits": 100
    }
  ]
}
```

Нулевой порог выключает соответствующее измерение. На Linux CPU использует
минутную нагрузку в процентах к числу доступных CPU. Память использует
`MemAvailable`. CLI получает `probe --profile PROFILE --auth-ref REF`.
Ответ сообщает `version`, `profile`, `authorized`, `availability`,
`balance_milliunits`, `rate_milliunits_per_hour` и `no_paid_overage`.
Неизвестный баланс, недоступный профиль или нулевой бюджет запрещают выбор.

Читайте `run status RUN --json`. Поле `test_placement` у Attempt показывает
выбранный маршрут. При `test_execution_unavailable` повторите `run drive RUN`
после освобождения ресурса или восстановления профиля.

### Подготовить пилот Colab CPU

1. Подготовьте публичный снимок через `python3 -B scripts/prifly_colab_snapshot.py SHA go-smoke DIRECTORY`.
   Для полного набора выберите `go-test`. Для проверки прав доступа выберите
   `go-permissions` (три теста `internal/runtime`) или `go-cli-permissions` (12 тестов `cmd/prifly`).
   Скрипт скачивает точный SHA из публичного
   репозитория Core и возвращает манифест `source.json`.
2. Используйте абсолютный путь к `scripts/prifly_colab.py` в поле `cli` профиля.
   Замените пример `version: v1` в профиле машины точной версией официального CLI из `colab version`.
   Укажите ту же версию в настройках аккаунта. Адаптер возвращает её через `probe`.
   В `auth_ref` укажите абсолютный путь к файлу настроек аккаунта.
   Файл задаёт `cli` и `version` официального Colab CLI, `auth_home` и
   приватный каталог `account_state`. Используйте один каталог на аккаунт
   для всех Run машины.
3. Сверьте `source.json` с разрешёнными SHA, SHA-256 и набором тестов.
   Скопируйте эти значения в `snapshot` профиля машины и в `snapshot` настроек аккаунта.
   Подтвердите запрет платного перерасхода через `no_paid_overage: true`.
   Задайте консервативный предел CPU в `max_rate_milliunits_per_hour`.
   `colab usage` сообщает текущую ставку аккаунта. После выделения VM адаптер
   проверяет её до загрузки, после каждой части архива и во время исполнения.
   При ненулевой ставке до выделения сеанса адаптер считает аккаунт занятым, даже если список сеансов пуст.
   Задайте `timeout_seconds` больше 50 секунд. Последние 50 секунд нужны для остановки.
4. Привяжите к корневой стадии `scripts/prifly_colab_worker.py` и два модуля
   `prifly_colab_remote.py` и `prifly_colab_snapshot.py`. Передайте путь к
   снимку в машинной переменной `PILOT_SOURCE_SNAPSHOT`. Выделите порт
   `report` для JSON-отчёта и маршруты `pass`, `fail` и `needs_revision`.
   Тайм-аут исполнителя должен покрывать тайм-аут адаптера и запись результата.

Core закрепляет `snapshot` при допуске и передаёт его программе через `PRIFLY_TEST_SNAPSHOT`.
Если облачный запуск ждёт с причиной `snapshot_required`, настройте утверждённый снимок и повторите `run drive`.
До этого Core не вызывает CLI провайдера. Облачный вердикт без отчёта оставляет попытку в `uncertain`.
Сохраните рядом с профилем машины приватный каталог `<путь к профилю>.jobs`.
Исполнитель создаёт его для записи выбора провайдера. Для этого нужны права записи в родительский каталог.
При тайм-ауте или повреждении ответа `execute` исполнитель один раз вызывает `recover` у выбранного провайдера.
Он не повторяет `execute`.
При переходе между провайдерами отчёт хранит причины отказов в `provider_refusals`.
Для перехода требуется подтверждённый отказ с нулевым резервом и без признаков исполнения.
Core проверяет поле `outcome` в содержимом порта `report`. Поле `summary` служит описанием.
Используйте JSON в UTF-8 с уникальными ключами ASCII в нижнем регистре. Повтор ключа делает подтверждение недействительным.
При отказе допустим только исходный замер свободного аккаунта. Дополнительные замеры требуют сверки.
Если Core не смог закрепить CLI резервного провайдера, поле `digest` остаётся пустым. Исполнитель пропускает этого провайдера.
Если проверка архива завершилась с `input_rejected`, восстановите точный утверждённый архив перед следующим `run drive`.
Это правило действует и при локальном запуске. Исполнитель не передаёт повреждённый архив другому провайдеру.
При подтверждённом отказе всех провайдеров следующий `run drive` проверяет доступность заново.

Если ядро Colab работает от root, обёртка запускает тесты от `nobody` без дополнительных групп.
Если обёртка не может сменить пользователя, она завершает подготовку с ошибкой.
Поля `test_uid` и `test_gid` в отчёте показывают идентификаторы пользователя и группы тестового процесса.
Поле `temporary_directory_mode` показывает права каталога задания.
Обёртка сохраняет до 192 КиБ каждого потока. При превышении лимита ошибка `output_truncated` означает сбой исполнения.
Поле `truncated_streams` перечисляет обрезанные потоки. Поле `process_exit_code` сохраняет код процесса для диагностики.
Нулевой код при неполном выводе не подтверждает успех.
При автоматической и ручной сверке Core проверяет размер каждого потока в байтах UTF-8.
Он отклоняет отчёт о результате тестов с превышением лимита даже без отметки об обрезке.

После потери ответа `exec` адаптер проверяет ID сеанса и расход, затем запрашивает отчёт даже при статусе `IDLE`.
Поле `exec_exit_code` хранит полученный код CLI. Поле `report.exit_code` хранит код тестовой команды.
Без полного отчёта для утверждённого снимка исполнитель не выдаёт `pass`.
После истечения исходного срока сверка разрешает только установление принадлежности сеанса, остановку, подтверждение и учёт расхода.

При тайм-ауте `usage` или `sessions` адаптер один раз повторяет только этот запрос.
Он сохраняет исходный срок и резерв. Если повторный `usage` во время тестов тоже не ответил,
адаптер переходит к остановке. При недоступном списке сеансов он сверяет имя через `status`.
Команда `stop` получает только подтверждённый ID сеанса задания.

Если адаптер не подтвердил отсутствие сеанса или не получил итоговый `usage`,
он удерживает резерв и блокирует новые задания аккаунта.
Сохраните каталог аккаунта и журнал выбора провайдера.
При отмене адаптер продолжает очистку после завершения процесса исполнителя.
Если адаптер завершился с ошибкой, исполнитель один раз вызывает `recover` у того же провайдера.
Если остановка осталась неизвестной, сохраните резерв. Владелец может завершить сверку вручную.

1. Сверьте ключ задания `job` из журнала выбора с записью `<job>.job.json` в каталоге аккаунта.
2. Сохраните результат сверки в приватный файл вне репозитория.

   ```sh
   scripts/prifly_colab.py recover --profile cpu --auth-ref "$ACCOUNT" --job-id "$JOB" > "$REPORT"
   ```

3. Проверьте успешное завершение команды, `phase=stopped`, ID сеанса, исходный Attempt и отчёт.
4. Если владелец подтвердил выполнение внешнего действия, приложите отчёт к его решению.

   ```sh
   prifly --project "$AUTHORITY" run resolve "$RUN" --attempt "$ATTEMPT" --outcome applied \
     --reason "Владелец подтвердил остановку сеанса задания" --test-report "$REPORT"
   ```

```text
неизвестная остановка → recover → подтверждённая остановка → run resolve → ссылка на отчёт
```

Поле `recovered_test_report` у Attempt содержит ссылку для `artifact export`.
Артефакт сохраняет исходный JSON, включая `report.exit_code`. Run завершает неопределённую попытку как `failed`.
Подтверждение владельца не создаёт вердикт программы и не повторяет тесты.
Хеш находится в имени записи `HASH.job.json` в каталоге аккаунта.
Если тесты ещё выполняются, сверка продолжает наблюдение в пределах исходного срока.
После истечения срока адаптер переходит к остановке. Сверка не вызывает `new` и `exec`.
Если CLI не сопоставляет имя сеанса с удалённым ID, сверку завершает владелец.

## Storage status и reviewed budget

```sh
"$PRIFLY_BIN" --project "$authority_root" storage budget show --json
"$PRIFLY_BIN" --project "$authority_root" doctor --storage --json
"$PRIFLY_BIN" --project "$authority_root" storage budget set --bytes 1073741824 \
  --reason 'Обоснованное увеличение' --prepare --json
"$PRIFLY_BIN" --project "$authority_root" storage budget set --bytes 1073741824 \
  --reason 'Обоснованное увеличение' --expected-review-digest "$REVIEW_DIGEST" \
  --command "$COMMAND_ID" --json
```

Пример числа — 1 GiB, не рекомендуемый универсальный budget.
Budget — finite logical-page ceiling, а не свободное место OS. Диапазон target: 64 KiB..64 GiB.
Prepare read-only показывает target/current budget и review digest; apply требует тот же target/reason и stable command.
Изменившийся review отказывается. Поддержанный путь повышает budget; не обещайте произвольное уменьшение.
Apply не запускает Run заново. После успешного обслуживания продолжите existing Run разрешённым drive/recovery.
`doctor --storage` выводит diagnostic даже при ошибке; неизвестное состояние не называется здоровым.

## Integrity и claims

```sh
"$PRIFLY_BIN" --project "$authority_root" doctor --json
"$PRIFLY_BIN" --project "$authority_root" doctor --claim "$CLAIM" --json
```

Doctor читает integrity и текущие ограничения; он не даёт разрешение вручную менять authority state.
Storage migration и saved Run semantics имеют разные версии.
Старый writer не становится совместимым только потому, что новый read-only клиент открыл authority.

## Очистка через monitor

Full monitor показывает размер blocks, blobs и свободное место на диске authority root.
APFS clones/snapshots могут разделять blocks; оценка не является точным обещанием освобождения физических bytes.
Review удаления перечисляет exact candidates и объём; изменившийся план отказывается.
Pending/uncertain executions, unresolved effects, claims и dependent sources защищены.
Пакеты, shared bytes, настройки, audit и receipts сохраняются по контракту обслуживания.
Внешние repositories и цели symlink не удаляются.

```text
закрыть writers -> review candidates -> подтвердить exact plan -> cleanup -> VACUUM
```

Обслуживание требует exclusive access. Активный CLI/driver блокирует cleanup; операция его не прерывает.
Перед cleanup обновите clients и закройте старые writers, которые не участвуют в cooperative lock protocol.
VACUUM требует дополнительного места и может сообщить отдельную ошибку.
Удаление необратимо и не удаляет backup. Не заменяйте reviewed cleanup командой `rm -rf authority`.

См. также [monitor](observability.md), [storage recovery guide](../authoring/storage-recovery-guide.md), [control/receipts](control.md).

## Переход на поколение хранения Run 1

Нужен Core 0.13.106+ с `run_storage_generation`. Поколение хранения определяет, какие Run владелец может снять одной операцией.
Новая authority начинает поколение 1 при создании. На существующей установке смена бинарника сама по себе сохраняет поколение 0.

1. Выберите каталог authority. Зафиксируйте срок хранения резервной копии или решение владельца отказаться от неё.
2. Посмотрите список на согласованной копии установки. Проверьте идентификатор authority, путь и поколение.
3. Завершите активную работу прежним Core, если хотите снять эти Run при первом переходе.
4. Остановите процессы, которые держат authority открытой. Повторите просмотр на выбранной установке.
5. Сверьте каждый ID в `runs` и причины в `protected`. Подтвердите digest именно этого просмотра.

```sh
prifly --project "$authority_root" --json storage runs preview
prifly --project "$authority_root" --json storage runs retire --expected-review-digest "$review_digest"
```

```text
Копия → просмотр → завершение активной работы → просмотр выбранной authority
                                                        ↓
                                     подтверждение → переход → квитанция
```

`history_bytes` оценивает размер снимков и данных событий выбранных Run в SQLite. На диске освободившиеся страницы доступны SQLite для повторного использования.
Переход сохраняет общие blob, индексы вложений сохранённых Run, рабочие каталоги и квитанции команд. Для удаления файлов используйте отдельный просмотр штатной очистки.

Первое подтверждение переводит authority в поколение 1, в том числе при пустом списке удаления.
После перехода старый клиент получает `unsupported_storage_version`.
Новый клиент может продолжить работу с защищёнными Run. Следующий просмотр рассматривает только оставшиеся Run поколения 0.
Привязки очереди и [эпика](epics.md) защищают связанные Run. Эти Run указаны в `protected` результата preview.
Сохранённый дочерний Run удерживает источник fork, recovery или continuation.

При `cleanup_plan_changed` запросите свежий список. При потере ответа повторите ту же команду с прежним digest.
CLI возвращает `run_retired` для снятого ID. Полный монитор и Light возвращают тот же код и HTTP 410.

## Очистка истории эпика

Обычная очистка защищает историю Run, пока её удерживает эпик.
Используйте действие [«Удалить завершённый эпик»](epics.md#удалить-завершённый-эпик) в Full.
После сбоя откройте отчёт для исходной операции. Он показывает выполненные действия и остаток.

## Полный сброс локальной установки

`prifly reset --full-force` проверяет все известные локальные Authority текущего пользователя. Команда показывает пути и типы данных, оценку освобождаемого места и блокировки. Если список можно применить, вывод содержит `digest`.

```text
Поиск → Предпросмотр → Подтверждение → Удаление → Отчёт
                                          │
                                   Продолжение по ID
```

1. Выполните `prifly reset --full-force`. Добавьте `--json` для обработки вывода скриптом.
2. Проверьте `search_roots`. Сюда входят текущий каталог Authority и текущий и прежний реестры локального монитора. Для незарегистрированных Authority повторите предпросмотр с одним или несколькими `--scan-root DIR`.
3. Проверьте `objects`. Статус `local_work` у рабочей копии означает, что удаление затронет показанные файлы или локальные коммиты. Подтверждение охватывает также ignored-файлы и пути, скрытые флагами индекса Git.
4. Выполните `prifly reset --full-force --confirm DIGEST` с теми же `--scan-root`, если они использовались. Изменение списка или состояния требует нового digest.
5. Если сброс прервался, возьмите `operation_id` из отчёта или обычного предпросмотра. Выполните `prifly reset --full-force --resume ID`. Если оставшийся объект изменился и команда показала новый digest, проверьте остаток и передайте `--resume ID --confirm DIGEST`.

Сброс удаляет историю и служебные данные подтверждённых Authority. Исходные Git-репозитории, обычные checkout, Git refs, установленная программа и авторские файлы сохраняются. Занятая Authority, недоступный известный корень или недоказанное владение рабочей копией блокируют применение. Сброс сохраняет цели символических ссылок и отказывается удалять вложенные Git-репозитории.

Если появился claim за пределами подтверждённого списка, освободите его штатной командой `claim release`. Затем снова запросите остаток. Если файл настроек изменился или вошёл в индекс Git, остаток помечает оставшиеся настройки как `preserve_author_file`. Сброс сохраняет эти файлы. При прерывании каталог проверяется по списку подтверждённых записей. Новая запись блокирует продолжение. Сброс возвращает перенесённые авторские настройки на исходный путь. Каталог данных, который вошёл в индекс Git, блокирует удаление. Для рабочей копии сброс завершает удаление записей каталога перед удалением регистрации Git.

Чтобы снова создать Authority, выполните `prifly project init --repository DIR` для профиля проекта или `prifly init DIR` для отдельной Authority. `project init` повторно использует сохранённые настройки `.prifly/local.yaml`.
