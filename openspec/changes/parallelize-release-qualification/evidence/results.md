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

## Этап 2. Параллельный e2e

Проверенный SHA — `47d56753a04d6ed9cbe2ab88cbf0d64e8b506ddf`. Оба workflow выполнили полный набор на этом SHA. [verify 47210837831, попытка 1](https://github.com/StenHigh/prifly/actions/runs/47210837831) · [qualify 47210848152, попытка 1](https://github.com/StenHigh/prifly/actions/runs/47210848152)

`verify` занял **2:51**. `qualify` занял **8:06** (486 с). Разница с исходным `qualify` — +1345 с экономии (+73.5%).
Разница с предыдущим этапом — +144 с (+22.9%).

| Задача | Задержка до runner, с | Длительность | Длительность, с |
|---|---:|---:|---:|
| [e2e build](https://github.com/StenHigh/prifly/actions/runs/47210848152/job/144627616002) | 2 | 0:55 | 55 |
| [e2e compatibility](https://github.com/StenHigh/prifly/actions/runs/47210848152/job/144628215107) | 3 | 2:37 | 157 |
| [e2e core](https://github.com/StenHigh/prifly/actions/runs/47210848152/job/144628215228) | 3 | 1:34 | 94 |
| [e2e extension-points](https://github.com/StenHigh/prifly/actions/runs/47210848152/job/144628215110) | 3 | 1:12 | 72 |
| [e2e unified](https://github.com/StenHigh/prifly/actions/runs/47210848152/job/144628215099) | 3 | 1:29 | 89 |
| [e2e workflow-composition](https://github.com/StenHigh/prifly/actions/runs/47210848152/job/144628215222) | 3 | 3:34 | 214 |
| [preflight](https://github.com/StenHigh/prifly/actions/runs/47210848152/job/144627529676) | 2 | 0:06 | 6 |
| [race cmd/prifly 0/3](https://github.com/StenHigh/prifly/actions/runs/47210848152/job/144627616128) | 2 | 7:54 | 474 |
| [race cmd/prifly 1/3](https://github.com/StenHigh/prifly/actions/runs/47210848152/job/144627616134) | 2 | 5:41 | 341 |
| [race cmd/prifly 2/3](https://github.com/StenHigh/prifly/actions/runs/47210848152/job/144627616001) | 2 | 4:27 | 267 |
| [race internal/runtime 0/3](https://github.com/StenHigh/prifly/actions/runs/47210848152/job/144627616148) | 2 | 5:09 | 309 |
| [race internal/runtime 1/3](https://github.com/StenHigh/prifly/actions/runs/47210848152/job/144627616022) | 2 | 4:41 | 281 |
| [race internal/runtime 2/3](https://github.com/StenHigh/prifly/actions/runs/47210848152/job/144627616041) | 2 | 4:05 | 245 |
| [race other packages](https://github.com/StenHigh/prifly/actions/runs/47210848152/job/144627615943) | 3 | 2:10 | 130 |

Сумма длительностей задач — **2734 с**. Самая долгая задача — `race cmd/prifly 0/3`, **7:54**. Задержку до runner считаем от создания задачи до её старта. Время пропущенных задач в таблицу не входит.

| Задача | Образ runner | Go | Cache Actions |
|---|---|---|---|
| e2e build | ubuntu-26.04 20261129.15.1 | go1.27.4 | hit |
| e2e compatibility | ubuntu-26.04 20261129.15.1 | go1.27.4 | — |
| e2e core | ubuntu-26.04 20261129.15.1 | — | — |
| e2e extension-points | ubuntu-26.04 20261129.15.1 | — | — |
| e2e unified | ubuntu-26.04 20261129.15.1 | — | — |
| e2e workflow-composition | ubuntu-26.04 20261129.15.1 | — | — |
| race cmd/prifly 0/3 | ubuntu-26.04 20261122.9.1 | go1.27.4 | hit |
| race cmd/prifly 1/3 | ubuntu-26.04 20261122.9.1 | go1.27.4 | hit |
| race cmd/prifly 2/3 | ubuntu-26.04 20261129.15.1 | go1.27.4 | hit |
| race internal/runtime 0/3 | ubuntu-26.04 20261122.9.1 | go1.27.4 | hit |
| race internal/runtime 1/3 | ubuntu-26.04 20261129.15.1 | go1.27.4 | hit |
| race internal/runtime 2/3 | ubuntu-26.04 20261129.15.1 | go1.27.4 | hit |
| race other packages | ubuntu-26.04 20261129.15.1 | go1.27.4 | hit |

Маршрут e2e от старта задачи сборки до завершения последней группы занял **4:32** (272 с). На первом этапе цельная задача e2e заняла **7:21**. Разница — +169 с. В логах подтверждены все 17 сценариев, сверка бинария во всех группах и две проверки совместимости.

Во втором прогоне семь race-артефактов подтвердили те же 13 пакетов и все 1210
тестов верхнего уровня двух разбитых пакетов. `tag-release.py --dry-run` принял
точный SHA с прямыми `verify` и `qualify` в первой попытке.

Самая долгая задача обоих прогонов — одна группа race для CLI. Изменение
маршрута e2e сократило его собственное время. Разница полного qualify включает
также разброс длительности race и условий runner, перечисленных в таблицах.

### Локальные проверки

`make release-ci-check`, `make scripts-check` и строгая проверка OpenSpec
прошли. Новый тест ёмкости прошёл за 3,35 с. При добавленной ошибке в сценарии
процесс завершился и освободил слот. Проверка общего бинария отклонила чужой
SHA и файл с изменённой контрольной суммой.

Первый локальный `ci-check-once` прошёл Go-тесты и остановился на системном
Go 1.27.2 в дочернем `staticcheck`. Повтор с Go 1.27.4 в `PATH` достиг
20-минутного предела тестов CLI. В runtime на этом хосте часть проверок также
достигла своих пределов ожидания. Результаты локальных запусков относятся
к той же версии исходников, которую CI проверил успешно.

Первый полный местный `make e2e` прошёл core и extension-points. Сценарий
композиции остановился на 60-секундном ожидании `run next`. Отдельный повтор
композиции и unified с тем же бинарём и `GOMAXPROCS=2` прошёл.
Вместе с core и extension-points он подтвердил все 17 локальных сценариев.

Полный повтор `ci-check-once` прошёл с Go 1.27.4 и `GOMAXPROCS=2`.
Локальный предел Go-пакета в этом повторе — `TEST_TIMEOUT=40m`.
Проверка охватила staged-байты коммита с итоговыми CI-замерами.

## Контроль после ревью

Проверенный SHA — `1ba67753b599d7366d7e6a577aa4d7d1220ed74c`. Оба workflow выполнили полный набор на этом SHA. [verify 47220925892, попытка 1](https://github.com/StenHigh/prifly/actions/runs/47220925892) · [qualify 47220931277, попытка 1](https://github.com/StenHigh/prifly/actions/runs/47220931277)

`verify` занял **2:48**. `qualify` занял **8:23** (503 с). Это на 1328 с (72,5%) меньше исходного замера и на 17 с больше замера второго этапа.

После ревью каждая из шести race-групп сверяет журнал тестов со своим
ожидаемым списком. Контрольный прогон подтвердил все шесть сверок,
все группы e2e и обе проверки совместимости. `tag-release.py --dry-run`
принял этот SHA. Локально прошли 100 тестов скриптов. Подстановка журнала
соседней группы привела к ожидаемому отказу. Полный локальный прогон выше
относится к снимку до усиления проверок.

## Финальный контроль

Проверенный SHA — `177961fb5ffb5491213771d46b3638f04655d46a`. Оба workflow выполнили полный набор в первой попытке. [verify 47223822547](https://github.com/StenHigh/prifly/actions/runs/47223822547) · [qualify 47223827528](https://github.com/StenHigh/prifly/actions/runs/47223827528)

`verify` занял **3:09**. `qualify` занял **10:13** (613 с). Это на 1218 с (66,5%) меньше исходного замера. Самая долгая задача — [`race cmd/prifly 0/3`](https://github.com/StenHigh/prifly/actions/runs/47223827528/job/144672841611), **10:00**.

Маршрут e2e от начала сборки до завершения последней группы занял **4:20**. CI подтвердил все четыре группы e2e, обе проверки совместимости и сверку журнала в каждой из шести групп race.

После второго ревью проверка контракта ищет команды в `run` обязательных шагов. Три регрессионных теста подтверждают отказ при замене вызова комментарием. Локально прошли 103 теста скриптов. `tag-release.py --dry-run` принял проверенный SHA.
