[Индекс](index.md) · [Справочник автора](../authoring/epic-plan-guide.md)

# Эпик

Эпик связывает один Run оркестратора с графом задач. Хост открывает отдельный чат каждой готовой задачи. Core допускает зависимую задачу, когда каждый нужный Run успешен и его результат подтверждён.

## Запуск и наблюдение

1. Проверьте capabilities `epic_orchestration` и `epic_resource_wait`.
2. Запустите объявленный Workflow оркестратора до его стадии ожидания завершения.
3. Утвердите граф и прикрепите его к Run оркестратора.
4. Запустите совместимый хост. Прочитайте результат через `show`.

```sh
prifly project epic open --file epic.json --command-id epic:open --json
prifly project epic show --run "$COORDINATOR" --json
prifly project epic host --run "$COORDINATOR" --watch \
  --adapter /absolute/path/to/approved-adapter --allow-execution --json
```

Каждая команда принимает `--repository DIR`. Обычный project CLI выбирает authority из локального профиля. Хост без `--adapter` проверяет готовые Run и ресурсы. Хост с адаптером также работает с чатами.

## Изменить лимит активного эпика

Для команды нужна capability `epic_parallelism_control`. Прочитайте `version` и `parallelism` из `show`. Укажите новый лимит от 1 до числа задач и выберите стабильный ID команды.

```sh
prifly project epic show --run "$COORDINATOR" --json
prifly project epic set-parallelism --run "$COORDINATOR" --parallelism 2 \
  --expected-version "$EPIC_VERSION" --command-id "$COMMAND_ID" --json
```

После повышения работающий хост использует новые слоты при следующей сверке. После понижения задачи с занятым слотом продолжают работу в тех же чатах, Run и worktrees. Новый допуск ждёт, пока число занятых слотов станет меньше лимита. При потере квитанции повторите команду с теми же аргументами. При отказе из-за версии прочитайте эпик снова и используйте новый ID команды.

Лимит ресурса `heavy` действует только на стадии, которые запрашивают этот ресурс. Пока `heavy` занят, готовая задача может получить слот эпика, чат и Run и выполнить обычные стадии.

## Запуск в чате задачи

Выберите объявленный запуск и параметры. Прочитайте exact review digest из `project questionnaire --prepare`. Передайте те же данные и стабильный ID команды в `project start`.

```sh
prifly project questionnaire --prepare --launch report --host "$HOST" \
  --epic-run "$COORDINATOR" --epic-task "$TASK" --epic-chat "$CHAT" --json
prifly project start --launch report --host "$HOST" \
  --epic-run "$COORDINATOR" --epic-task "$TASK" --epic-chat "$CHAT" \
  --command-id "$COMMAND" --expected-launch-digest "$DIGEST" --json
```

Если Workflow исполняет объявленную программу, добавьте `--allow-execution` после просмотра команды и файлов программы. При Git-запуске можно указать закреплённую базу через `--workspace worktree --workspace-commit COMMIT`. Оба вызова учитывают этот коммит.

## Дождаться, продолжить или отменить

`project epic command --file COMMAND.json` принимает форму `epic-command/1`. Используйте текущую версию из `show` в `expected_version` и стабильный `command_id`.

Действия оператора включают `pause`, `resume`, `cancel`, `retry`, `replace-chat` и `close-task`. Причина обязательна для повтора, замены чата и окончательного закрытия задачи. Если неизвестно, создался ли чат, сначала проверьте сохранённую операцию. Закрытие чата оркестратора или перезапуск хоста сохраняют Run ID.

Если агенту в чате не хватает обязательного входа или совместимого Workflow, запишите `wait-launch` с причиной. После решения используйте `resume-launch` для того же чата. Core ещё раз проверяет допуск.

Если запуск оборвался и Run не появился, проверьте следы внешнего выполнения. Запишите `resolve-launch` с ID исходной команды в `operation_id` и причиной в `reason`. Core блокирует команду, пока работает диспетчер или уже существует Run. После подтверждённой сверки используйте новый ID команды запуска.

Хост принимает ответ только из текущего чата, от согласованного участника и для текущего запроса. `project epic answer --file ANSWER.json` доставляет форму `epic-answer/1`. Ответ во время паузы сохраняется. Продолжение ждёт снятия паузы и свободных ресурсов.

## Проверяемые примеры

- [Эпик без Git](../workflows/epic-artifacts/README.md) проверяет два входящих результата и продолжение Run при освобождении ресурса.
- [Эпик с MR](../workflows/epic-merge-request/README.md) показывает решение в чате, проверку текущей ревизии и закрепление базы рабочей копии.

Рабочую конфигурацию Codex и GitLab принимайте отдельно в проекте сценариев. Локальные примеры используют тестовый хост. [Подключение Codex и перенос сценария в GitLab](../epic-hosts/README.md).
