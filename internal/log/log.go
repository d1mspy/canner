package log

import (
	"os"
	"strings"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"gopkg.in/natefinch/lumberjack.v2"
)

const (
	// levels
	LevelDebug = "debug"
	LevelInfo  = "info"
	LevelWarn  = "warn"
	LevelErr   = "error"

	// roles
	RoleParent = "parent"
	RoleChild  = "child"
)

// глобальный логгер
var global *zap.Logger

type Options struct {
	Dev        bool   // вывод stderr (true - console, false - JSON)
	Level      string // "debug"/"info"/"warn"/"error"
	FilePath   string // путь до файла с логами (если пусто, то вывод только в stderr)
	Role       string // "parent"/"child"
	Container  string // id/hash бандла
	BundlePath string // путь к бандлу
	PID        int
}

// В каждом процессе логгер инициализируется строго 1 раз
func Init(opts Options) error {
	// настройка уровня
	lvl := zap.NewAtomicLevel()
	switch strings.ToLower(opts.Level) {
	case LevelDebug:
		lvl.SetLevel(zap.DebugLevel)
	case LevelWarn:
		lvl.SetLevel(zap.WarnLevel)
	case LevelErr:
		lvl.SetLevel(zap.ErrorLevel)
	default:
		lvl.SetLevel(zap.InfoLevel)
	}

	// формат
	conEncCfg := zapcore.EncoderConfig{ // console
		TimeKey:       "ts",
		LevelKey:      "level",
		MessageKey:    "msg",
		CallerKey:     "caller",
		StacktraceKey: "stack",
		EncodeTime: func(t time.Time, enc zapcore.PrimitiveArrayEncoder) {
			enc.AppendString(t.Format(time.RFC3339Nano))
		},
		EncodeLevel:  zapcore.LowercaseColorLevelEncoder,
		EncodeCaller: zapcore.ShortCallerEncoder,
	}
	jsonEncCfg := conEncCfg // json
	jsonEncCfg.EncodeLevel = zapcore.LowercaseLevelEncoder

	// stderr
	var stderrCore zapcore.Core
	if opts.Dev {
		stderrCore = zapcore.NewCore(
			zapcore.NewConsoleEncoder(conEncCfg),
			zapcore.AddSync(os.Stderr),
			lvl,
		)
	} else {
		stderrCore = zapcore.NewCore(
			zapcore.NewJSONEncoder(jsonEncCfg),
			zapcore.AddSync(os.Stderr),
			lvl,
		)
	}

	cores := []zapcore.Core{stderrCore}

	// file core (если задан путь)
	if opts.FilePath != "" {
		if f, err := os.OpenFile(opts.FilePath, os.O_CREATE|os.O_APPEND, 0o640); err == nil {
            _ = f.Close()
        }
		lj := &lumberjack.Logger{
			Filename:   opts.FilePath,
			MaxSize:    10, // Mb
			MaxBackups: 3,
			MaxAge:     7, // дней
			Compress:   true,
		}
		fileCore := zapcore.NewCore(
			zapcore.NewJSONEncoder(jsonEncCfg),
			zapcore.AddSync(lj),
			lvl,
		)
		cores = append(cores, fileCore)
	}

	// собираем логгер
	core := zapcore.NewTee(cores...)
	logger := zap.New(core,
		zap.AddCaller(), // file:line
		zap.AddCallerSkip(1),
		zap.AddStacktrace(zap.ErrorLevel),
	)

	// дефолтные поля
	logger = logger.With(
		zap.String("app", "canner"),
		zap.String("role", opts.Role),
		zap.String("cid", opts.Container),
		zap.Int("pid", opts.PID),
		zap.String("bundle", opts.BundlePath),
	)

	global = logger
	return nil
}

// L возвращает глобальный логгер.
// Если Init еще не вызвали - вернет dev-логгер по умолчанию
func L() *zap.Logger {
	if global != nil {
		return global
	}
	l, _ := zap.NewDevelopment()
	return l
}

// With возвращает производный логгер с дополнительными полями
func With(fields ...zap.Field) *zap.Logger {
	return L().With(fields...)
}

// Sync сбрасывает буферы
func Sync() {
	_ = L().Sync()
}
