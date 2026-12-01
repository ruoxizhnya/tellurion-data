package ingest

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// 本文件是**数据源接入边界**：新数据源只需要「注册一个模块 + 在配置里挂载」，
// 不需要改本包的链、闸门、ETL、写面，也不需要改装配层（ADR-0013）。
//
// 三层分工（刻意分开，别合并）：
//   - 注册面 `Connector`（`declaration.go`）：这个源声明了什么语义，开机期
//     `Registry.Register` fail-closed 拒收漏声明；
//   - 运行时面 `DataSourceAdapter`（`adapter.go`）：怎么取数，作业期由
//     `Registry.Fetch` 按链调用；
//   - **挂载面 `SourceModule`（本文件）**：这个源怎么被构造出来、拿什么配置、
//     排在链的哪个位置。它是「装不装、装几个、谁优先」的唯一边界。
//
// 为什么工厂拿 `MountContext` 而不是直接拿参数：内置传输（`*tushare.Client`
// 等）由装配方预建后经 `Transports` 注入，而外部模块的配置是环境里的不透明
// 键值；两者形状不同、生命周期不同，合并成一个参数会让「内置模块」与
// 「动态模块」长成两种接口。`MountContext` 同时给出两条，模块各取所需。

// 挂载面哨兵。errors.Is 分诊：invalid = 模块或工厂本身坏；already = 重名；
// not_registered = 配置点了没装的模块；not_selectable = 该模块不支持被关闸。
var (
	ErrModuleInvalid           = errors.New("ingest: source module is invalid")
	ErrModuleAlreadyRegistered = errors.New("ingest: source module already registered")
	ErrModuleNotRegistered     = errors.New("ingest: source module not registered")
	ErrModuleNotSelectable     = errors.New("ingest: source module cannot be enabled/disabled")
)

// MountSettings 是挂载时给模块的不透明配置（来自 `DATA_SOURCE_<NAME>_<KEY>`）。
//
// 只承载「该模块自己的参数」（端点、开关、凭据），不承载跨模块口径：
// 数据类型的 wire 形状与可见语义走 `Declarations` / `Schema`，不在这里。
type MountSettings map[string]string

// Value 取配置值（裁掉两侧空白）；缺失返回空串。
func (s MountSettings) Value(key string) string {
	return strings.TrimSpace(s[key])
}

// Bool 读布尔开关：只有 `strconv.ParseBool` 认得的值才算 true，
// 解析失败按 false 处理（宁可关闸，不因拼错而默认放行）。
func (s MountSettings) Bool(key string) bool {
	v, err := strconv.ParseBool(strings.TrimSpace(s[key]))
	return err == nil && v
}

// MountContext 是构造一个模块时能看到的全部输入。
type MountContext struct {
	// Module 是挂载名（= `SourceModule.Name`），供日志与错误信息用。
	Module string
	// Settings 是该模块自己的配置；未配置时为 nil。
	Settings MountSettings
	// Transports 是装配方预建的内置传输束（外部模块通常用不到）。
	Transports Transports
}

// ModuleFactory 构造一个数据源的运行时对象。
//
// 契约：
//   - 返回的 adapter 必须非 nil，且 `Name()` 必须等于模块名（名字是链与
//     落库来源的坐标，不许一个模块两个名字）；
//   - 没配好（缺凭据 / 缺端点）**不要**返回错误，返回一个 `Enabled()==false`
//     的 adapter：注册面（声明 / schema）在写面上仍然需要，缺配置不该让
//     整个进程起不来；
//   - 只有「模块本身写错了」（参数无法解释、依赖构造失败）才返回错误，
//     它在启动期 fail-closed。
type ModuleFactory func(MountContext) (DataSourceAdapter, error)

// SourceModule 是一个可挂载的数据源模块。
type SourceModule struct {
	// Name 是挂载名，也是 connector 名（跨仓契约，改名等于换源）。
	Name string
	// Factory 在挂载时被调用一次。
	Factory ModuleFactory
	// WriteSpecs 声明本模块要写的**新**数据类型（DATA-WRITE-SPEC-REGISTRY）。
	//
	// 只描述形状（表 / 列 / PK / 数值列 / 日期列），**不含建表**：表必须在
	// `internal/schema` 的 DDL 里登记且属于可写 A 集，否则挂载期就拒。
	// 已由内置 connector 服务的 data_type 不许再声明（避免两套形状抢同一类型）。
	WriteSpecs []WriteSpec
	// ReadSpecs 声明**读面**形状（DATA-READ-SPEC-REGISTRY）：只补「区间列 +
	// 可见时间锚点 + 不暴露的列」，列集派生自同名的 WriteSpec。不声明 ⇒ 该
	// data_type 进得来、读不出去（`GET /declared/{data_type}` 404）。
	ReadSpecs []ReadSpec
}

var (
	moduleMu sync.RWMutex
	// registeredModules 只放**外部**模块：12 个内置 connector 由
	// `builtinModules()` 直接给出，不进全局表（它们不随 init 顺序变化，
	// 也不需要被覆盖）。
	registeredModules = map[string]SourceModule{}
)

// RegisterModule 登记一个外部数据源模块（通常在模块包自己的 `init` 或
// 装配包的 `Register()` 里调用）。
//
// 重名一律拒收：后者覆盖前者会让「配了 A 装上了 B」成为可能，而链上的
// 名字看起来完全正常。
func RegisterModule(m SourceModule) error {
	name := strings.TrimSpace(m.Name)
	if name == "" {
		return fmt.Errorf("%w: empty module name", ErrModuleInvalid)
	}
	if m.Factory == nil {
		return fmt.Errorf("%w: module %q has a nil factory", ErrModuleInvalid, name)
	}
	m.Name = name
	moduleMu.Lock()
	defer moduleMu.Unlock()
	if _, dup := registeredModules[name]; dup {
		return fmt.Errorf("%w: %q", ErrModuleAlreadyRegistered, name)
	}
	registeredModules[name] = m
	return nil
}

// RegisteredModules 返回外部模块的快照（按名字排序）。
func RegisteredModules() []SourceModule {
	moduleMu.RLock()
	out := make([]SourceModule, 0, len(registeredModules))
	for _, m := range registeredModules {
		out = append(out, m)
	}
	moduleMu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// MountConfig 是挂载计划：`Order` 决定兜底链优先级，`Settings` 按模块名给配置。
//
// 语义（与 `DATA_SOURCES` / `DATA_SOURCE_<NAME>_<KEY>` 一一对应）：
//   - `Order` 为空 = 历史默认：12 个内置 connector 按声明顺序登记，外部模块
//     按名字排序接在后面，各源启停由模块自己决定；
//   - `Order` 非空 = **紧选择**：列出的模块排到链首并保留自身启停判定，
//     未列出的模块仍然登记（声明面/写面需要），但一律关闸（`SetEnabled(false)`）。
//     于是「配了新源却不小心把老源也留在出网清单里」不会发生。
type MountConfig struct {
	Order    []string
	Settings map[string]MountSettings
}

// Mount 按挂载计划装出一个注册表。这是生产装配的唯一入口。
func Mount(transports Transports, cfg MountConfig) (*Registry, error) {
	modules, known, err := allModules()
	if err != nil {
		return nil, err
	}
	order, err := resolveOrder(modules, known, cfg)
	if err != nil {
		return nil, err
	}
	if err := validateSettingsModules(known, cfg.Settings); err != nil {
		return nil, err
	}

	reg := NewRegistry()
	built := make(map[string]DataSourceAdapter, len(order))
	for _, name := range order {
		module := known[name]
		adapter, buildErr := module.Factory(MountContext{
			Module:     name,
			Settings:   cfg.Settings[name],
			Transports: transports,
		})
		if buildErr != nil {
			return nil, fmt.Errorf("%w: module %q failed to build: %w", ErrModuleInvalid, name, buildErr)
		}
		if adapter == nil {
			return nil, fmt.Errorf("%w: module %q built a nil adapter", ErrModuleInvalid, name)
		}
		if got := adapter.Name(); got != name {
			return nil, fmt.Errorf("%w: module %q built an adapter named %q", ErrModuleInvalid, name, got)
		}
		if err := reg.Register(adapter); err != nil {
			return nil, err
		}
		built[name] = adapter
	}

	// 写面形状声明：挂载期校验（结构 + 表已登记且在 A 集 + 不许覆盖内置类型），
	// 通过后挂到注册表上，由装配层交给写面（DATA-WRITE-SPEC-REGISTRY）。
	if err := attachWriteSpecs(reg, order, known, built); err != nil {
		return nil, err
	}
	// 读面形状声明：派生自写面声明（同一张表），只补区间列 + 可见时间锚点。
	// 顺序不能反——读面校验要按 data_type 查写面声明。
	if err := attachReadSpecs(reg, order, known); err != nil {
		return nil, err
	}

	if len(cfg.Order) == 0 {
		return reg, nil
	}
	listed := make(map[string]bool, len(cfg.Order))
	for _, name := range cfg.Order {
		listed[strings.TrimSpace(name)] = true
	}
	for name, adapter := range built {
		if listed[name] {
			continue
		}
		toggle, ok := adapter.(interface{ SetEnabled(bool) })
		if !ok {
			return nil, fmt.Errorf("%w: module %q is not listed in the mount order but cannot be disabled", ErrModuleNotSelectable, name)
		}
		toggle.SetEnabled(false)
	}
	return reg, nil
}

// attachWriteSpecs 校验挂载期声明并挂到注册表上。
//
// 三条硬规则：
//   - 结构自洽（PK / Numeric / DateColumns ⊆ Columns，表已登记且在 A 集）；
//   - 不许抢内置 connector 已经服务的 data_type（同一个类型两套写面形状，
//     谁生效取决于调用顺序——那种歧义比拒绝启动危险得多）；
//   - 同一 data_type 不许被两个外部模块同时声明。
func attachWriteSpecs(reg *Registry, order []string, known map[string]SourceModule, built map[string]DataSourceAdapter) error {
	builtinNames := make(map[string]bool)
	for _, m := range builtinModules() {
		builtinNames[m.Name] = true
	}
	builtinTypes := make(map[string]string)
	for name, adapter := range built {
		if !builtinNames[name] {
			continue
		}
		for _, dataType := range adapter.SupportedTypes() {
			builtinTypes[dataType] = name
		}
	}

	claimed := make(map[string]string)
	var specs []WriteSpec
	for _, name := range order {
		module := known[name]
		if len(module.WriteSpecs) == 0 {
			continue
		}
		if err := validateWriteSpecs(name, module.WriteSpecs); err != nil {
			return err
		}
		for _, spec := range module.WriteSpecs {
			dataType := strings.TrimSpace(spec.DataType)
			if owner, ok := builtinTypes[dataType]; ok {
				return fmt.Errorf("%w: module %q declares data_type %q which builtin connector %q already serves",
					ErrWriteSpecInvalid, name, dataType, owner)
			}
			if owner, ok := claimed[dataType]; ok {
				return fmt.Errorf("%w: data_type %q declared by both %q and %q", ErrWriteSpecInvalid, dataType, owner, name)
			}
			claimed[dataType] = name
			spec.DataType = dataType
			specs = append(specs, spec)
		}
	}
	reg.setWriteSpecs(specs)
	return nil
}

// allModules 返回内置 + 外部模块的全集，并建出名字索引。
//
// 外部模块不许与内置重名：顶替一个内置名字会让「配了 tushare 却装上一个
// 假 tushare」在链、日志、落库来源三处都看不出来。
func allModules() ([]SourceModule, map[string]SourceModule, error) {
	builtins := builtinModules()
	modules := make([]SourceModule, 0, len(builtins)+len(registeredModules))
	known := make(map[string]SourceModule, len(builtins)+len(registeredModules))
	for _, m := range builtins {
		modules = append(modules, m)
		known[m.Name] = m
	}
	for _, m := range RegisteredModules() {
		if _, collision := known[m.Name]; collision {
			return nil, nil, fmt.Errorf("%w: module %q shadows a builtin connector", ErrModuleAlreadyRegistered, m.Name)
		}
		modules = append(modules, m)
		known[m.Name] = m
	}
	return modules, known, nil
}

// resolveOrder 把配置里的优先级列表解析成最终装配顺序。
func resolveOrder(modules []SourceModule, known map[string]SourceModule, cfg MountConfig) ([]string, error) {
	if len(cfg.Order) == 0 {
		out := make([]string, 0, len(modules))
		for _, m := range modules {
			out = append(out, m.Name)
		}
		return out, nil
	}

	seen := make(map[string]bool, len(cfg.Order))
	out := make([]string, 0, len(modules))
	for _, raw := range cfg.Order {
		name := strings.TrimSpace(raw)
		if name == "" {
			return nil, fmt.Errorf("%w: empty module name in the mount order", ErrModuleInvalid)
		}
		if seen[name] {
			return nil, fmt.Errorf("%w: module %q listed twice in the mount order", ErrModuleInvalid, name)
		}
		if _, ok := known[name]; !ok {
			return nil, fmt.Errorf("%w: %q (mount order)", ErrModuleNotRegistered, name)
		}
		seen[name] = true
		out = append(out, name)
	}
	// 未列出的模块仍然登记（声明面需要），排在列出的之后，保持默认顺序。
	for _, m := range modules {
		if !seen[m.Name] {
			out = append(out, m.Name)
		}
	}
	return out, nil
}

// validateSettingsModules 拒收「给没注册的模块配了参数」：这是拼写错误的
// 强信号，静默忽略会让「配了却还是没生效」变成运算期谜题。
func validateSettingsModules(known map[string]SourceModule, settings map[string]MountSettings) error {
	for name := range settings {
		if _, ok := known[name]; !ok {
			return fmt.Errorf("%w: %q (mount settings)", ErrModuleNotRegistered, name)
		}
	}
	return nil
}

// 环境变量名（与 `docs/dataflow.md` §2「挂载」一节对应）。
const (
	// EnvMountOrder 声明出网模块及其优先级，逗号分隔。
	EnvMountOrder = "DATA_SOURCES"
	// envModuleSettingsPrefix 是模块配置前缀：`DATA_SOURCE_<NAME>_<KEY>=value`。
	envModuleSettingsPrefix = "DATA_SOURCE_"
)

// ParseMountConfig 从环境变量读挂载计划。
//
// 传入 `os.Environ()`；拆成 `[]string` 是为了让解析可被纯函数测试。
//
// 只消费两种前缀：`DATA_SOURCES` 与 `DATA_SOURCE_<NAME>_<KEY>`；其余环境变量
// 不碰。`<NAME>` 大小写不敏感、按最长匹配（`TUSHARE_MACRO` 不会被
// `TUSHARE` 吃掉），`<KEY>` 统一小写。
func ParseMountConfig(environ []string) (MountConfig, error) {
	modules, _, err := allModules()
	if err != nil {
		return MountConfig{}, err
	}
	names := make([]string, 0, len(modules))
	for _, m := range modules {
		names = append(names, m.Name)
	}
	// 长名优先匹配，避免 `tushare` 抢走 `tushare_macro` 的配置。
	sort.SliceStable(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })

	cfg := MountConfig{}
	for _, entry := range environ {
		key, value, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		upperKey := strings.ToUpper(key)
		if upperKey == EnvMountOrder {
			order, err := parseOrderList(value)
			if err != nil {
				return MountConfig{}, err
			}
			cfg.Order = order
			continue
		}
		if !strings.HasPrefix(upperKey, envModuleSettingsPrefix) {
			continue
		}
		rest := key[len(envModuleSettingsPrefix):]
		moduleName, keyName, ok := splitModuleSetting(rest, names)
		if !ok {
			return MountConfig{}, fmt.Errorf("%w: cannot attribute %q to a registered module", ErrModuleNotRegistered, key)
		}
		if cfg.Settings == nil {
			cfg.Settings = make(map[string]MountSettings)
		}
		if cfg.Settings[moduleName] == nil {
			cfg.Settings[moduleName] = MountSettings{}
		}
		cfg.Settings[moduleName][keyName] = strings.TrimSpace(value)
	}
	return cfg, nil
}

// parseOrderList 解析 `DATA_SOURCES` 的值：逗号分隔、裁空白、丢空项、
// 同名列两次即配置错（同名的两份优先级无法解释）。
func parseOrderList(value string) ([]string, error) {
	var order []string
	seen := map[string]bool{}
	for _, part := range strings.Split(value, ",") {
		name := strings.TrimSpace(part)
		if name == "" {
			continue
		}
		if seen[name] {
			return nil, fmt.Errorf("%w: module %q listed twice in %s", ErrModuleInvalid, name, EnvMountOrder)
		}
		seen[name] = true
		order = append(order, name)
	}
	return order, nil
}

// splitModuleSetting 把 `<NAME>_<KEY>` 拆成模块名与小写配置键。
func splitModuleSetting(rest string, names []string) (moduleName, keyName string, ok bool) {
	upperRest := strings.ToUpper(rest)
	for _, name := range names {
		prefix := strings.ToUpper(name) + "_"
		if strings.HasPrefix(upperRest, prefix) {
			return name, strings.ToLower(rest[len(prefix):]), true
		}
	}
	return "", "", false
}
