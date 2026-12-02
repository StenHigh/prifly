# Выбор ветки по записанному решению

Нужен Core 0.13.101+ с `choice_runtime_decision`.
[Сценарий](workflows/guarded.yaml) использует `$decisions.prepare.allow` в WorkflowRevision 9.
Источник значения — ответ на объявленный runtime-вопрос [`allow`](decisions/allow.yaml).

| Состояние решения | Переход Choice |
|---|---|
| Ответ отсутствует | `on_unknown` завершает Run без второго шага. |
| Ответ `false` | `default` завершает Run без второго шага. |
| Ответ `true` | Ветка `allowed` запускает `perform`. |

Проверка подаёт `true` в выход шага подготовки во всех случаях. Записанный ответ при этом определяет ветку.
В событии `stage.choice_decided` поле `route` показывает переход. Поле `inputs[].decision` указывает на запись решения.

Из корня Core запустите проверку с абсолютным путём к бинарнику. Она создаёт тестовую authority и сохраняет результат в указанном временном каталоге.

```sh
go build -o /tmp/prifly-choice ./cmd/prifly
python3 -B test/e2e/verify-decision-choice.py \
  --binary /tmp/prifly-choice --target "$(mktemp -d)"
```

Проверка также показывает замену ответа до отправки результата и чтение принятого выбора после `project continue`.
[Как прочитать выбор ветки](../../operations/decisions.md#как-проверить-выбор-ветки).
