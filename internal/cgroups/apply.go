package cgroups

import (
	"canner/internal/log"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/opencontainers/runtime-spec/specs-go"
	"go.uber.org/zap"
)

func cgLog() *zap.Logger {
	return log.With(zap.String("package", "cgroups"))
}

var errLimitFileMissing = errors.New("limit file missing")

const (
	cgPrefix        = "/sys/fs/cgroup"
	cgV2Controllers = "/sys/fs/cgroup/cgroup.controllers"

	// права
	dirPerm  = 0o755
	filePerm = 0o644

	// CPU default и границы
	defaultCPUPeriod = 100_000
	minCPUShares     = 2
	maxCPUShares     = 262_144

	// blkio.weight v1 границы
	blkioMin = 10
	blkioMax = 1000

	// ключи need (функция neededControllers)
	ctrMemory = "memory"
	ctrCPU    = "cpu"
	ctrCpuset = "cpuset"
	ctrPids   = "pids"
	ctrIO     = "io"
)

// Apply создает cgroup по пути cgPath,
// включает необходимые контроллеры (cgroup.subtree_control)
// во всех родительских cgroup, выставляет лимиты из resources
func Apply(cgPath string, resources *specs.LinuxResources) error {
	cgLog().Debug("creating cgroup...")

	if !strings.HasPrefix(cgPath, cgPrefix+string(os.PathSeparator)) && cgPath != cgPrefix {
		cgLog().Warn("invalid cgroups path", zap.String("path", cgPath))
		return fmt.Errorf("invalid cgroups path: %s", cgPath)
	}

	// проверка что в системе cgroups v2
	if _, err := os.Stat(cgV2Controllers); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			cgLog().Warn(fmt.Sprintf("cgroups v2 required: %s not found", cgV2Controllers))
			return fmt.Errorf("cgroups v2 required: %s not found", cgV2Controllers)
		}
		cgLog().Warn("failed to get stat", zap.String("path", cgV2Controllers))
		return fmt.Errorf("failed to get %s stat: %w", cgV2Controllers, err)
	}

	// создание cgroup
	err := os.MkdirAll(cgPath, dirPerm)
	if err != nil {
		cgLog().Warn("failed to create cgroup", zap.String("path", cgPath), zap.Error(err))
		return fmt.Errorf("failed to create cgroup %s: %w", cgPath, err)
	}

	need := neededControllers(resources)
	if len(need) == 0 {
		cgLog().Debug("cgroup created, no limits detected", zap.String("path", cgPath))
		return nil
	}

	err = enableControllersAlongPath(cgPath, need)
	if err != nil {
		cgLog().Warn("failed to enable controllers", zap.String("cgroup", cgPath), zap.Error(err))
		return fmt.Errorf("failed to enable controllers %s: %w", cgPath, err)
	}

	if need[ctrMemory] {
		err = writeMemoryLimits(cgPath, resources.Memory)
		if err != nil {
			cgLog().Warn("failed to write memory limits", zap.Error(err))
			return fmt.Errorf("failed to write memory limits: %w", err)
		}
	}

	if need[ctrCPU] {
		err = writeCPULimits(cgPath, resources.CPU)
		if err != nil {
			cgLog().Warn("failed to write CPU limits", zap.Error(err))
			return fmt.Errorf("failed to write CPU limits: %w", err)
		}
	}

	if need[ctrCpuset] {
		parent := filepath.Dir(cgPath)
		err = ensureParentCpusetSeed(parent)
		if err != nil {
			cgLog().Warn("failed to check or enable parent's cpuset limits", zap.String("path", parent), zap.Error(err))
			return fmt.Errorf("failed to check or enable parent's cpuset limits %s: %w", parent, err)
		}
		err = writeCpusetLimits(cgPath, resources.CPU)
		if err != nil {
			cgLog().Warn("failed to write cpuset limits", zap.Error(err))
			return fmt.Errorf("failed to write cpuset limits: %w", err)
		}
	}

	if need[ctrPids] {
		err = writePidsLimits(cgPath, resources.Pids)
		if err != nil {
			cgLog().Warn("failed to write pids limits", zap.Error(err))
			return fmt.Errorf("failed to write pids limits: %w", err)
		}
	}

	if need[ctrIO] {
		err = writeIOLimits(cgPath, resources.BlockIO)
		if err != nil {
			if errors.Is(err, errLimitFileMissing) {
				cgLog().Warn("io limits partially or fully skipped", zap.Error(err))
			} else {
				cgLog().Warn("failed to write IO limits", zap.Error(err))
				return fmt.Errorf("failed to write IO limits: %w", err)
			}
		}
	}

	cgLog().Debug("cgroup created")
	return nil
}

// neededControllers определяет, какие контроллеры нужно включить
// для выставления лимитов в cgroup.
// Ключи в возвращаемом map: "memory", "cpu", "cpuset", "pids", "io"
func neededControllers(resources *specs.LinuxResources) map[string]bool {
	need := make(map[string]bool)
	if resources == nil {
		return need
	}

	// memory
	if m := resources.Memory; m != nil {
		if m.Limit != nil || m.Swap != nil || m.Reservation != nil {
			need[ctrMemory] = true
		}
	}

	// cpu + cpuset
	if c := resources.CPU; c != nil {
		if c.Shares != nil || c.Quota != nil || c.Period != nil {
			need[ctrCPU] = true
		}
		if c.Cpus != "" || c.Mems != "" {
			need[ctrCpuset] = true
		}
	}

	// pids
	if p := resources.Pids; p != nil {
		if p.Limit != 0 {
			need[ctrPids] = true
		}
	}

	// io
	if io := resources.BlockIO; io != nil {
		if io.Weight != nil || len(io.ThrottleReadBpsDevice) > 0 ||
			len(io.ThrottleWriteBpsDevice) > 0 || len(io.ThrottleReadIOPSDevice) > 0 ||
			len(io.ThrottleWriteIOPSDevice) > 0 {
			need[ctrIO] = true
		}
	}

	return need
}

// enableControllersAlongPath включает нужные из need контроллеры (cgroup.subtree_control)
// по всему пути от целевой cgroup (leafPath) до корня /sys/fs/cgroup
func enableControllersAlongPath(leafPath string, need map[string]bool) error {
	cur := filepath.Clean(leafPath)
	root := "/sys/fs/cgroup"
	for {
		parent := filepath.Dir(cur)
		if parent == cur || parent == "." {
			break
		}
		if err := enableOnParent(parent, need); err != nil {
			return fmt.Errorf("failed to enable controllers %s: %w", parent, err)
		}
		if parent == root {
			break
		}
		cur = parent
	}
	return nil
}

// enableOnParent включает нужные из need контроллеры (cgroup.subtree_control) в конкретной cgroup (parent)
func enableOnParent(parent string, need map[string]bool) error {
	controllersPath := filepath.Join(parent, "cgroup.controllers")
	data, err := os.ReadFile(controllersPath)
	if err != nil {
		return fmt.Errorf("failed to read file %s: %w", controllersPath, err)
	}

	have := strings.Fields(string(data))
	if len(have) == 0 {
		return nil
	}

	var plus []string
	for _, h := range have {
		if need[h] {
			plus = append(plus, "+"+h)
		}
	}
	if len(plus) == 0 {
		return nil
	}

	subtree := filepath.Join(parent, "cgroup.subtree_control")
	return writeString(subtree, strings.Join(plus, " "))
}

// установка лимитов

func writeMemoryLimits(cgPath string, m *specs.LinuxMemory) error {
	if m.Limit != nil {
		if err := writeString(filepath.Join(cgPath, "memory.max"), intOrMax(*m.Limit)); err != nil {
			return fmt.Errorf("failed to write memory.max: %w", err)
		}
	}
	if m.Reservation != nil {
		if err := writeString(filepath.Join(cgPath, "memory.low"), fmt.Sprint(*m.Reservation)); err != nil {
			return fmt.Errorf("failed to write memory.low: %w", err)
		}
	}
	if m.Swap != nil {
		if err := writeString(filepath.Join(cgPath, "memory.swap.max"), intOrMax(*m.Swap)); err != nil {
			return fmt.Errorf("failed to write memory.swap.max: %w", err)
		}
	}
	return nil
}

func writeCPULimits(cgPath string, c *specs.LinuxCPU) error {
	if c.Shares != nil {
		if w := sharesToWeight(*c.Shares); w > 0 {
			if err := writeString(filepath.Join(cgPath, "cpu.weight"), strconv.Itoa(w)); err != nil {
				return fmt.Errorf("failed to write cpu.weight: %w", err)
			}
		}
	}
	if c.Quota != nil || c.Period != nil {
		period := uint64(defaultCPUPeriod)
		if c.Period != nil && *c.Period > 0 {
			period = *c.Period
		}
		line := fmt.Sprintf("max %d", period)
		if c.Quota != nil && *c.Quota > 0 {
			line = fmt.Sprintf("%d %d", *c.Quota, period)
		}
		if err := writeString(filepath.Join(cgPath, "cpu.max"), line); err != nil {
			return fmt.Errorf("failed to write cpu.max: %w", err)
		}
	}
	return nil
}

func writeCpusetLimits(cgPath string, c *specs.LinuxCPU) error {
	if c.Cpus == "" || c.Mems == "" {
		return fmt.Errorf("cpuset requires both CPU.Cpus and CPU.Mems")
	}

	parent := filepath.Dir(cgPath)

	effMems, err := readFileString(filepath.Join(parent, "cpuset.mems.effective"))
	if err != nil || effMems == "" {
		return fmt.Errorf("parent %s has no cpuset.mems.effective: %w", parent, err)
	}
	effCpus, err := readFileString(filepath.Join(parent, "cpuset.cpus.effective"))
	if err != nil || effCpus == "" {
		return fmt.Errorf("parent %s has no cpuset.cpus.effective: %w", parent, err)
	}

	if ok, err := isSubsetList(c.Mems, effMems); err != nil {
		return fmt.Errorf("invalid mems format %q: %w", c.Mems, err)
	} else if !ok {
		return fmt.Errorf("cpuset.mems=%q is not a subset of parent effective=%q", c.Mems, effMems)
	}
	if ok, err := isSubsetList(c.Cpus, effCpus); err != nil {
		return fmt.Errorf("invalid cpus format %q: %w", c.Cpus, err)
	} else if !ok {
		return fmt.Errorf("cpuset.cpus=%q is not a subset of parent effective=%q", c.Cpus, effCpus)
	}

	curMems, _ := readFileString(filepath.Join(cgPath, "cpuset.mems"))
	curCpus, _ := readFileString(filepath.Join(cgPath, "cpuset.cpus"))
	targetMems := strings.TrimSpace(c.Mems)
	targetCpus := strings.TrimSpace(c.Cpus)
	if curMems == targetMems && curCpus == targetCpus {
		return nil
	}

	if err := writeString(filepath.Join(cgPath, "cpuset.mems"), targetMems); err != nil {
		return fmt.Errorf("failed to write cpuset.mems: %w", err)
	}
	if err := writeString(filepath.Join(cgPath, "cpuset.cpus"), targetCpus); err != nil {
		return fmt.Errorf("failed to write cpuset.cpus: %w", err)
	}
	return nil
}

func writePidsLimits(cgPath string, p *specs.LinuxPids) error {
	if err := writeString(filepath.Join(cgPath, "pids.max"), intOrMax(p.Limit)); err != nil {
		return fmt.Errorf("failed to write pids.max: %w", err)
	}
	return nil
}

func writeIOLimits(cgPath string, blkio *specs.LinuxBlockIO) error {
	var skipped []string
	wroteSomething := false

	// io.weight
	if blkio.Weight != nil {
		wPath := filepath.Join(cgPath, "io.weight")
		if _, err := os.Stat(wPath); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				skipped = append(skipped, "io.weight")
			} else {
				return fmt.Errorf("failed to get file stat %s: %w", wPath, err)
			}
		} else {
			w := blkioToIOWeight(*blkio.Weight)
			if err := writeString(wPath, strconv.Itoa(w)); err != nil {
				return fmt.Errorf("failed to write io.weight: %w", err)
			}
			wroteSomething = true
		}
	}

	// io.max
	var b strings.Builder
	for _, td := range blkio.ThrottleReadBpsDevice {
		_, _ = fmt.Fprintf(&b, "%d:%d rbps=%d\n", td.Major, td.Minor, td.Rate)
	}
	for _, td := range blkio.ThrottleWriteBpsDevice {
		_, _ = fmt.Fprintf(&b, "%d:%d wbps=%d\n", td.Major, td.Minor, td.Rate)
	}

	for _, td := range blkio.ThrottleReadIOPSDevice {
		_, _ = fmt.Fprintf(&b, "%d:%d riops=%d\n", td.Major, td.Minor, td.Rate)
	}
	for _, td := range blkio.ThrottleWriteIOPSDevice {
		_, _ = fmt.Fprintf(&b, "%d:%d wiops=%d\n", td.Major, td.Minor, td.Rate)
	}

	if b.Len() > 0 {
		maxPath := filepath.Join(cgPath, "io.max")
		if _, err := os.Stat(maxPath); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				skipped = append(skipped, "io.max")
			} else {
				return fmt.Errorf("failed to get file stat %s: %w", maxPath, err)
			}
		} else {
			f, err := os.OpenFile(filepath.Join(cgPath, "io.max"), os.O_WRONLY|os.O_TRUNC, 0)
			if err != nil {
				return fmt.Errorf("failed to open io.max: %w", err)
			}
			defer f.Close()
			if _, err := f.WriteString(b.String()); err != nil {
				return fmt.Errorf("failed to write io.max: %w", err)
			}
			wroteSomething = true
		}
	}

	if len(skipped) > 0 && !wroteSomething {
		return fmt.Errorf("%w: %s", errLimitFileMissing, strings.Join(skipped, ", "))
	}
	if len(skipped) > 0 {
		return fmt.Errorf("%w: partially skipped %s", errLimitFileMissing, strings.Join(skipped, ", "))
	}
	return nil
}

// ensureParentCpusetSeed записывает значения из
// <parent>/cpuset.{mems,cpus}.effective в <parent>/cpuset.{mems,cpus}
// соответственно, если эти файлы пустые
func ensureParentCpusetSeed(parent string) error {
	if err := seedOne(filepath.Join(parent, "cpuset.mems"),
		filepath.Join(parent, "cpuset.mems.effective")); err != nil {
		return fmt.Errorf("seed parent mems: %w", err)
	}
	if err := seedOne(filepath.Join(parent, "cpuset.cpus"),
		filepath.Join(parent, "cpuset.cpus.effective")); err != nil {
		return fmt.Errorf("seed parent cpus: %w", err)
	}
	return nil
}

// seedOne записывает значения из файла effPath в файл path,
// если в path пусто.
// effPath - путь к cpuset.{mems,cpus}.effective;
// path - путь к cpuset.{mems,cpus}
func seedOne(path, effPath string) error {
	cur, err := readFileString(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%s is missing (cpuset not enabled): %w", path, err)
		}
		return err
	}
	if cur != "" {
		return nil
	}

	eff, err := readFileString(effPath)
	if err != nil {
		return err
	}
	if eff == "" {
		return fmt.Errorf("%s is empty; cannot seed from effective", effPath)
	}
	if err := writeString(path, eff); err != nil {
		var perr *os.PathError
		if errors.As(err, &perr) && (errors.Is(perr.Err, syscall.EPERM) || errors.Is(perr.Err, syscall.EBUSY)) {
			return fmt.Errorf("cannot seed %s: %w (check no-internal-processes / children subsets)", path, err)
		}
		return fmt.Errorf("failed to seed %s: %w", path, err)
	}
	return nil
}

// isSubsetList проверяет, что список вида "0-3,5,7" (child)
// является подмножеством списка parent. Подходит и для mems, и для cpus
func isSubsetList(child, parent string) (bool, error) {
	cs, err := parseCPUList(child)
	if err != nil {
		return false, err
	}
	ps, err := parseCPUList(parent)
	if err != nil {
		return false, err
	}
	for v := range cs {
		if !ps[v] {
			return false, nil
		}
	}
	return true, nil
}

// parseCPUList разбирает "0-3,5,7" в множество чисел.
func parseCPUList(s string) (map[int]bool, error) {
	s = strings.TrimSpace(s)
	out := make(map[int]bool)
	if s == "" {
		return out, nil
	}
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if i := strings.IndexByte(part, '-'); i >= 0 {
			loStr := strings.TrimSpace(part[:i])
			hiStr := strings.TrimSpace(part[i+1:])
			lo, err1 := strconv.Atoi(loStr)
			hi, err2 := strconv.Atoi(hiStr)
			if err1 != nil || err2 != nil || lo > hi {
				return nil, fmt.Errorf("bad range %q", part)
			}
			for v := lo; v <= hi; v++ {
				out[v] = true
			}
		} else {
			v, err := strconv.Atoi(part)
			if err != nil {
				return nil, fmt.Errorf("bad value %q", part)
			}
			out[v] = true
		}
	}
	return out, nil
}

// readFileString читает файл в строку, удаляет лишние пробелы и табуляции
func readFileString(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("%s file reading error: %w", path, err)
	}
	return strings.TrimSpace(string(data)), nil
}

// writeString перезаписывает файл по пути path строкой s
func writeString(path, s string) error {
	return os.WriteFile(path, []byte(s+"\n"), filePerm)
}

// sharesToWeight преобразует v1-подобные CPU.Shares [2,262144]
// в v2-вес cpu.weight [1,10000] линейным масштабированием
func sharesToWeight(shares uint64) int {
	if shares == 0 {
		return 0
	}
	if shares < minCPUShares {
		shares = minCPUShares
	}
	if shares > maxCPUShares {
		shares = maxCPUShares
	}
	return 1 + int((shares-2)*9999/262142)
}

// blkioToIOWeight преобразует v1-вес blkio.weight [10,1000]
// в v2-вес io.weight [1,10000] линейным масштабированием
func blkioToIOWeight(w uint16) int {
	if w < blkioMin {
		w = blkioMin
	}
	if w > blkioMax {
		w = blkioMax
	}
	return 1 + int((uint32(w)-10)*9999/990)
}

// intOrMax возвращает "max" для отрицательных значений,
// иначе число в строковом виде
func intOrMax(x int64) string {
	if x < 0 {
		return "max"
	}
	return fmt.Sprintf("%d", x)
}
