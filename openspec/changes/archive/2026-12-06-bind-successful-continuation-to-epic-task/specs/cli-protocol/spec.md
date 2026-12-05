## ADDED Requirements

### Requirement: CLI принимает явную команду привязки связанного Run

`project epic command --file COMMAND.json` SHALL принимать действие `bind-run` в форме `epic-command/2`. Команда MUST требовать `orchestrator_run_id`, `task_id`, `source_run_id`, `target_run_id`, `expected_version` и `command_id`. `source_run_id` SHALL обозначать текущий Run задачи. `target_run_id` SHALL обозначать выбранный успешный связанный Run.

CLI SHALL возвращать штатную квитанцию эпика либо Problem с кодом отказа. Повтор с тем же `command_id` и теми же данными MUST возвращать исходную квитанцию, в том числе после изменения версии эпика. Другие данные с тем же `command_id` MUST приводить к конфликту команды.

#### Scenario: Оператор выбирает результат из нескольких продолжений

- **WHEN** оператор получает версию через `project epic show` и указывает исходный и выбранный Run в `bind-run`
- **THEN** CLI передаёт Core именно указанные ID и ожидаемую версию
- **AND** квитанция показывает выбранный Run текущим и исходный Run в истории

#### Scenario: Оператор повторно использует ID для другого Run

- **WHEN** принятая команда уже привязала один Run, а оператор указывает другой `target_run_id` с тем же `command_id`
- **THEN** CLI возвращает конфликт команды и сохраняет текущую привязку
