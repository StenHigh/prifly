# Эпик без Git

Запустите пример из корня Core. Нужны Python 3, Node.js и бинарник Core с `epic_orchestration` и `epic_resource_wait`.

```sh
go build -o /tmp/prifly-epic ./cmd/prifly
python3 -B examples/workflows/epic-artifacts/demo.py /tmp/prifly-epic
```

```text
     ┌─ B ─┐
A ───┤     ├── D
     └─ C ─┘
```

1. Хост теряет ответ после создания чата A. Новый процесс восстанавливает тот же чат. Повтор `project start` возвращает тот же Run A.
2. A публикует отчёт. Два отдельных чата получают задачи B и C.
3. B занимает ресурс `heavy`. C ждёт этот ресурс в уже принятом Run.
4. Новый процесс хоста читает ожидание. После освобождения ресурса он продолжает C с тем же Run ID.
5. D получает отчёты B и C после их подтверждения.

Сценарий вызывает публичный CLI с отдельной временной Authority. Укажите новый путь в `PRIFLY_EPIC_EXAMPLE_DIR`, чтобы сохранить файлы и квитанции после прогона.
