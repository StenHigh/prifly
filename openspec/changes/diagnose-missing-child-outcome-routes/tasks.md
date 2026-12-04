## 1. Воспроизведение и границы

- [x] 1.1 Перенести минимальный граф из #30 в тест через публичный CLI. Воспроизвести обычные Compile, Start и Drive без worker. Проверить `failed` с `unhandled_child_outcome` и `succeeded` после добавления `on.rejected`. Указать проверенный baseline `v0.13.110` отдельно от повторного прогона на реализации.
- [x] 1.2 Добавить Repeat fixture с пропуском исхода вне `continue_on`, с литеральным `until=true` и с `any(true, exists(поле))`. Сначала проверить обычный Run для этих случаев. Зафиксировать фактические `unhandled_outcome`, фазу `repeat` и состояние Run. Для разового запуска использовать `python3 -B test/e2e/fixture_environment.py sh /полный/путь/к/проверке.sh`.
- [x] 1.3 Зафиксировать проверки выходных контрактов. Взять ранее собранный пакет и Run из совместимой fixture либо создать их baseline binary до запуска теста с новой сборкой. Проверить, что fixture использует исходные identities, сборку и Run Binding.

## 2. Проверка графа

- [x] 2.1 Реализовать чистый обход проверенных планов без чтения источников или изменения плана. Проверить вложенные Call и Repeat, Map и Parallel с вложенным Call, общий child, разные вызывающие стадии и одинаковые stage ID разных WorkflowRevision.
- [x] 2.2 Найти исходы по `finish` в структурно достижимом дочернем графе. Покрыть повторяющийся `finish`, объявленный исход без `finish`, пропущенный и исправленный маршрут Call. Сохранить штатный отказ для неизвестного ключа маршрута и отсутствующего target.
- [x] 2.3 Добавить правила Repeat по `continue_on`, `on_complete` и статически доказуемому `until`. Проверить `true` на последней итерации и `false` до лимита и на лимите. Проверить `any(true, exists(поле))` и `all(false, exists(поле))`. Подтвердить, что проверка не читает поле. Покрыть `unknown`, техническую ошибку и Predicate, который даёт только ошибку. Проверить, что `on_limit`, `on_unknown` и `on_error` не покрывают пропуск. Проверить, что технический сбой child и `operation_failed` не порождают требование к обычному Outcome.
- [x] 2.4 Проверить CLI на Predicate `until`, который зависит от поля. Строгая команда проходит, и Run с фактическим `true` сохраняет `unhandled_outcome` без нужного маршрута. Для `any(true, exists(поле))` обе строгие команды отказывают заранее. Добавление маршрута даёт ожидаемое завершение в обоих случаях.

## 3. CLI и граница записи

- [x] 3.1 Разделить подготовку итоговых компонентов и запись пакета. Подключить `--strict-child-outcome-routes` к Compile до первого создания каталога или записи компонента, включая Project profile `/2`. Тесты должны отличать отсутствие записи от удаления результата после отказа. Проверить `--explain` и сохранение форматов успешных ответов.
- [x] 3.2 Подключить тот же обход к точному launch plan в Start. Проверить отдельные scope Compile и Start на пакете с двумя workflow-компонентами. Покрыть поправку через composition, добавленный Call и два варианта b2. Проверить установленный child с точной ссылкой при наличии соседней более новой версии. Неразрешимые ссылки должны сохранять штатный отказ.
- [x] 3.3 Выполнить проверку нового Start до записи пакета, сводки, исполняемого preflight и мутаций. Проверить отсутствие package import, claim, Run и Git-изменений на отказе. Проверить ветки с очередью и эпиком на отсутствие reservations. Для раннего hook проверить отсутствие вызова при отказе и один вызов при успехе. Проверить, что после hook Start использует уже проверенные компоненты.
- [x] 3.4 Сохранить fingerprint, review digest и replay. Исключить флаг из общих данных fingerprint. Проверить Start с прежним review digest и повтор принятого запроса с изменённым флагом. Проверить default, явное `false` и неприменимость флага к prepare, continue и recover.
- [x] 3.5 Отобразить типизированный `runtime.Fault` штатным Problem. Проверить stderr, пустой stdout, exit `2`, код, `retryable`, безопасное действие и поля каждого нарушения в обоих режимах вывода. Проверить экранирование указателя, порядок и дедупликацию при изменённом порядке входов. Проверить усечение после 128 записей. Валидировать Problem существующей схемой и выполнить `make refusal-check`.

## 4. Совместимость и документация

- [x] 4.1 Сравнить полные байты пакетов при успешной сборке с флагом и без него. Проверить manifest, refs и Build Identity для действующих ветвей, включая b1 и b2. Проверить импорт старого SealedPackage и чтение/Drive прежнего Run после обновления редакции. Сверить pinned refs, применимые state/read versions и исходы. Проверить штатный старт без флага на прежнем неполном пакете.
- [x] 4.2 Объявить `project_strict_child_outcome_routes` через существующий `prifly capabilities`. Добавить строку в таблицу `examples/README.md` и показанные поля `call.on`, `repeat.continue_on`, `repeat.until`, `repeat.on_complete` в `examples/authoring/workflow-authoring-reference.yaml`. Указать минимальные поддерживаемые ревизии полей и выпуск Core с флагом после назначения версии выпуска. Проверить `TestEveryDeclaredCapabilityIsInTheAuthorIndex` и ручную сверку примеров с YAML.
- [x] 4.3 Обновить help, `examples/operations/commands.md`, `examples/operations/authoring.md`, `examples/operations/launch.md` и `examples/troubleshooting.md`. Показать запуск проверки, пример Problem, исправление Call и Repeat, границу статически доказуемого `until` и порядок preflight. Добавить строку в `examples/operations/capabilities.md` со ссылкой на процедуру в `authoring.md`. Выполнить `TestOperationsHandbookCoversEveryCLIFlagAndHelpEntry` и `TestOperationsCapabilityRoutesMatchInstalledEngine`. Проверить примеры через штатный собранный CLI.

## 5. Ворота

- [x] 5.1 Выполнить целевые тесты затронутых `internal/flow`, `cmd/prifly` и `internal/runtime`. Новые Go-тесты пометить `t.Parallel()` по правилам `AGENTS.md`. Проверить отказ и успешный запуск после исправления через реальные команды Compile, Start, Drive и Status.
- [x] 5.2 Выполнить `make check-fast`, `make schemas-check`, `openspec validate diagnose-missing-child-outcome-routes --strict`, `openspec status --change diagnose-missing-child-outcome-routes` и `git diff --check`. Проверить staged diff, если он есть. Сверить отсутствие изменений в опубликованных схемах, исторических manifests и `openspec/changes/archive/`. При изменении карты терминов выполнить `TestGlossaryBindings`; для этого среза новое понятие не требуется.
- [x] 5.3 Перед будущим коммитом выполнить полный прогон итогового снимка через `make ci-check-once CHECK_CONTEXT=<actual-profile> CHECK_FOR_COMMIT=1`. Указать фактический профиль в `CHECK_CONTEXT`. Отдельно учесть приёмку опубликованного Core по действующим release gates и проверить baseline Call/Repeat на точном выпущенном binary. Результат проверки документа или исходников не считать приёмкой выпуска.

## Свидетельства совместимости

- Опубликованный Linux amd64 Core `v0.13.110` проверен по SHA-256 из release manifest. Обычный Call завершил Run с `unhandled_child_outcome`. Добавление `on.rejected` дало `succeeded`. В трёх отрицательных случаях Repeat baseline записал `unhandled_outcome` в фазе `repeat`.
- Сравнение b1 проверяет все файлы пакета, манифест, Build Identity и Component Refs на baseline и на новой сборке с обоими значениями флага. Тест b2 сравнивает байты с флагом и без него и сверяет два разрешённых варианта child. Для Run от baseline проверены прежние версии чтения и состояния, WorkflowRevision, package lock и входные Artifact Refs.
- Локальный gate использует профиль `full`. Приёмка релизного SHA выполняется отдельно по действующим `verify` и `qualify`.
