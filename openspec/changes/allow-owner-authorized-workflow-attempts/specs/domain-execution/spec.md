## MODIFIED Requirements

### Requirement: Композиция workflow ограничена и учитывается целиком
Repeat MUST иметь finite max iterations, exit predicate и explicit on-limit
route. Fan-out MUST иметь sealed finite item manifest, stable item identity,
max instances/parallelism и result rules. Call graph MUST не иметь hidden
recursion; child depth, steps и control transitions MUST наследовать общий
Run budget, а локальные limits MUST только сужать policy ceiling.

Repeat MUST создать первую body iteration, проверить until после body и
выбирать declared completion, unknown или limit routes без implicit error
fallback. Expansion, restart или одинаковые definitions MUST не обнулять
consumed budget. Смена allowance MUST быть finite, authorized и не превышать
pinned ceiling.

Для объявленного маршрута владельца Core MUST раздельно учитывать исходный автоматический бюджет и конечную работу каждого адресного согласия. Сумма фактических шагов и переходов Run и его предков MUST сохраняться. Исчерпание исходного бюджета MUST допускать открытие следующего запроса, остановку и завершение уже разрешённого маршрута. Каждый допуск MUST проверять текущие права и локальные ограничения исполнения.

#### Scenario: Вложенный repeat исчерпывает общий budget
- **WHEN** локальные limits допускают больше работ, чем остаток Run
- **THEN** Core оставляет Run waiting для явного решения и не создаёт часть
  новых children незаметно

#### Scenario: Исходные бюджеты шагов и переходов исчерпаны
- **WHEN** вложенный вызов израсходовал исходный бюджет и владелец согласился на предъявленное действие
- **THEN** Core учитывает только объявленную работу этого согласия у всех предков
- **AND** соседняя ветвь не получает дополнительного бюджета, а успех открывает следующий объявленный шаг

#### Scenario: Допуск временно недоступен
- **WHEN** Core сохранил согласие, но ресурс занят или действует Stop
- **THEN** запись видна, действие не выдано, дальнейшая выдача требует обычного допуска
