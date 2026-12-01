## MODIFIED Requirements

### Requirement: Все composition limits учитываются целиком
Static and runtime checks MUST account together for calls, map, iterations,
retries, compensation, control transitions and resource claims. Local profile
limits MUST remain finite policy ceilings, not SLA; counters MUST not reset on
restart or new invocation. Structural validity, resolved refs, graph validity
and executable capability/admission MUST report distinct failure reasons.

Для новой ревизии автор MAY провести объявленный маршрут после лимита через повторяемый запрос владельцу. Компилятор MUST доказать конечность автоматического префикса, каждого маршрута от ответа и выхода. Действующий профиль MUST ограничивать каждый такой участок. Число отдельных явных согласий MUST оставаться открытым. Core MUST сохранять фактические счётчики и проверять принадлежность каждого расхода своему участку.

#### Scenario: Nested map exceeds global budget
- **WHEN** another child admission would exceed a Run ceiling
- **THEN** it is rejected or waits before creating unaccounted work

#### Scenario: Один граф обслуживает следующие решения
- **WHEN** владелец по очереди даёт согласия после достижения любого допустимого лимита workflow
- **THEN** каждый ответ открывает ровно одну попытку указанного действия, даже после нескольких полных серий
- **AND** до нового согласия допустимы только объявленные обработка результата, исправление и запрос либо выход

#### Scenario: Маршрут способен автоматически повторить защищённое действие
- **WHEN** объявленный маршрут позволяет повторно вызвать это действие через retry, повтор, вложенный вызов или обход запроса
- **THEN** компилятор отклоняет объявление до создания Run
