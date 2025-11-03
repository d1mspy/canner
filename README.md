# Canner
A lightweight container runtime written in Go, inspired by OCI runtime.
## Overview
Canner - это минималистичная реализация базовых механизмов контейнеризации Linux с поддержкой CLI-взаимодействия
Проект вдохновлен [OCI runtime](https://github.com/opencontainers/runtime-spec) и утилитой [runC](https://github.com/opencontainers/runc)
## Features 
- Изоляция через `UTS`, `PID`, `IPC`, `NET`, `MNT` namespaces
- Переключение корня с помощью `pivot_root`
- Использование `cgroups v2` для лимитов ресурсов
- Ограничения через `rlimits` и `capabilities`
- Автоматическая генерация `config.json` или использование уже существующего
- Файловая система контейнера в виде `overlayfs`
- CLI
## Requirements
- Работает только на Linux с `cgroups v2`, проект не поддерживает `cgroups v1` (рекомендуется версия ядра 5.0+)
- Go 1.20+
- Root-права (требуется доступ к `/sys/fs/cgroup`,  `/run` и т.п.)
## Installation & usage
### 1. Клонирование репозитория
```
git clone https://github.com/d1mspy/canner
cd canner
```
### 2. Сборка
```
go mod tidy
sudo go build -o /usr/local/bin/canner ./cmd
```
	*примечание: можно использовать любую другую директорию из `$PATH` вместо `/usr/local/bin`*
### 3. Проверка
Теперь должны стать доступны команды
```
canner --help
```
Пример вывода:
```
A lightweight container runtime

Usage:
  canner [command]

Available Commands:
  delete      delete container state and cleanup resources
  help        Help about any command
  kill        Stop a running container
  run         Create and run a container

Flags:
  -h, --help   help for canner

Use "canner [command] --help" for more information about a command.
```
### 4. Установка rootfs
Canner реализует только runtime-логику, поэтому image нужно установить вручную. Для тестирования рекомендуется использовать `alpine linux`, так как это лёгкий дистрибутив. Для наглядности будем использовать директорию `examples/bundle`, где в `examples/bundle/rootfs` положим файловую систему будущего контейнера:
```
mkdir -p examples/bundle/rootfs

# Загрузка Alpine 
wget -P examples/bundle https://dl-cdn.alpinelinux.org/alpine/v3.20/releases/x86_64/alpine-minirootfs-3.20.0-x86_64.tar.gz

# Распаковка архива в директорию rootfs
tar -xvzf examples/bundle/alpine-minirootfs-3.20.0-x86_64.tar.gz -C examples/bundle/rootfs/

# Удаление архива
rm examples/bundle/alpine-minirootfs-3.20.0-x86_64.tar.gz
```
### 5. Тестирование
#### Запуск контейнера
Теперь можно запускать контейнеры. Создание и запуск контейнера обеспечиваются командой `run`:
```
sudo canner run -b <path_to_bundle> <cmd>
```
##### Пример 1
Контейнер который живёт несколько секунд и выводит "hello from canner!" в терминал:
```
sudo canner run -b examples/bundle -- /bin/sh -c "sleep 1 && echo hello from canner! && sleep 2"
```
##### Пример 2
Контейнер, который выводит в терминал PID контейнера, список процессов, IP-адрес и рабочую директорию. Наглядно показывает изоляцию процесса:
```
sudo canner run -b examples/bundle -- /bin/sh -c '
  sleep 1;
  echo "PID(in the container): $$"; sleep 1;
  echo "ps:"; sleep 1;
  ps; sleep 1;
  echo "ip addr:"; sleep 1;
  ip addr show || ifconfig; sleep 1;
  echo "pwd:"; sleep 1;
  pwd; sleep 1;
  echo "Sleeping...";
  sleep 3;
  echo "Exiting now."; sleep 1;
'
```
#### Команда kill
```
sudo canner kill <id>
```
Чтобы её протестировать, можно запустить контейнер с командой `sleep`:
```
sudo canner run -b examples/bundle -- /bin/sh -c '
echo "Sleeping...";
sleep 9999;
'
```
ID контейнера отображается в логах в поле `cid`. Зная его с другого терминала можно запустить `canner kill`. Это просто убьёт процесс и контейнер мгновенно остановится.
#### Команда delete
После завершения контейнера, можно удалить его состояние и все связанные ресурсы с помощью команды:
```
sudo canner delete <id>
```
Эта команда удаляет всё содержимое в `/run/canner/<id>` и `cgroup`, если она еще существует.
В отличие от `canner delete`, после обычной автоматической очистки остаётся `/run/canner/<id>/state.json` и `/run/canner/<id>/logs/container.jsonl`.


## Notes
- В директории `examples` находится `config.template.json`. Это конфиг, который автоматически сгенерирует canner, если в бандле нет конфига и контейнер запустили вообще без аргументов
- Canner создаёт `config.json` только если его нет, можно запускать со своим
- Директории, которые использует canner: 
`/run/canner/<id>` - файловая система контейнера (существует только когда контейнер запущен), state.json, логи
`/sys/fs/cgroup/canner/<id>` - контрольная группа контейнера
