# Замеры предрелизной квалификации

Отправная точка — [исходный прогон v0.13.109](baseline.md).

## Этап 1. Параллельный race

Проверенный SHA — `6f590c0c3fc143074f4ab890707ce26aec234a59`. Оба workflow выполнили полный набор на этом SHA. [verify 47202924009, попытка 1](https://github.com/StenHigh/prifly/actions/runs/47202924009) · [qualify 47202931527, попытка 1](https://github.com/StenHigh/prifly/actions/runs/47202931527)

`verify` занял **2:23**. `qualify` занял **10:30** (630 с). Разница с исходным `qualify` — +1201 с экономии (+65.6%).

| Задача | Задержка до runner, с | Длительность | Длительность, с |
|---|---:|---:|---:|
| [e2e](https://github.com/StenHigh/prifly/actions/runs/47202931527/job/144599474752) | 2 | 7:21 | 441 |
| [preflight](https://github.com/StenHigh/prifly/actions/runs/47202931527/job/144599219498) | 3 | 0:21 | 21 |
| [race cmd/prifly 0/3](https://github.com/StenHigh/prifly/actions/runs/47202931527/job/144599474712) | 2 | 10:02 | 602 |
| [race cmd/prifly 1/3](https://github.com/StenHigh/prifly/actions/runs/47202931527/job/144599474694) | 2 | 7:30 | 450 |
| [race cmd/prifly 2/3](https://github.com/StenHigh/prifly/actions/runs/47202931527/job/144599474643) | 2 | 5:45 | 345 |
| [race internal/runtime 0/3](https://github.com/StenHigh/prifly/actions/runs/47202931527/job/144599474625) | 2 | 8:00 | 480 |
| [race internal/runtime 1/3](https://github.com/StenHigh/prifly/actions/runs/47202931527/job/144599474629) | 2 | 3:21 | 201 |
| [race internal/runtime 2/3](https://github.com/StenHigh/prifly/actions/runs/47202931527/job/144599474714) | 2 | 4:27 | 267 |
| [race other packages](https://github.com/StenHigh/prifly/actions/runs/47202931527/job/144599474524) | 3 | 2:08 | 128 |

Сумма длительностей задач — **2935 с**. Самая долгая задача — `race cmd/prifly 0/3`, **10:02**. Задержку до runner считаем от создания задачи до её старта. Время пропущенных задач в таблицу не входит.

| Задача | Образ runner | Go | Cache Actions |
|---|---|---|---|
| e2e | ubuntu-26.04 20261122.9.1 | go1.27.4 | hit |
| race cmd/prifly 0/3 | ubuntu-26.04 20261129.15.1 | go1.27.4 | hit |
| race cmd/prifly 1/3 | ubuntu-26.04 20261129.15.1 | go1.27.4 | hit |
| race cmd/prifly 2/3 | ubuntu-26.04 20261129.15.1 | go1.27.4 | hit |
| race internal/runtime 0/3 | ubuntu-26.04 20261129.15.1 | go1.27.4 | hit |
| race internal/runtime 1/3 | ubuntu-26.04 20261122.9.1 | go1.27.4 | hit |
| race internal/runtime 2/3 | ubuntu-26.04 20261129.15.1 | go1.27.4 | hit |
| race other packages | ubuntu-26.04 20261129.15.1 | go1.27.4 | hit |

Семь race-артефактов содержат события для всех 13 пакетов `go list -race ./...`.
В них 382 результата верхнего уровня у CLI и 828 у runtime. Сверка со списком
`go test -race -list` подтвердила каждое имя ровно один раз в своём пакете.

Исходный маршрут e2e на этом SHA успешно выполнил основной набор и обе
проверки совместимости. Замер записан до правок маршрута e2e.
