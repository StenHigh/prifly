## ADDED Requirements

### Requirement: Хост читает имя чата оркестратора до запуска

`project epic chat-name --epic-id ID` SHALL вернуть ответ `epic-chat-name/1` с именем чата оркестратора и ID выбранной Authority. Команда SHALL применять правила вычисления имени `project start` с `--epic-id`, включая `--epic-number` и `--run-name`. Команда MUST оставаться операцией чтения. Источник требований — `openspec/specs/cli-protocol/spec.md` и этот delta.

#### Scenario: Хост подготавливает именованный чат

- **WHEN** хост передаёт `default-688` для проекта Yolo
- **THEN** CLI возвращает `Yolo Epic: 688` и ID Authority проекта до допуска Run
