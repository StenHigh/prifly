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
