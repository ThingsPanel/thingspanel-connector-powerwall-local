# P041 旧版客户监测范围复核
- 原任务免费、meter/tesla-powerwall 单配置，独立插件，不覆盖 P056 Fleet Cloud，无现场访问、无官方认证、无真机通过。
- 旧版 Backup Gateway 2 厂家资料（README 链接）明确当地网络监测能力；当前官方 App 离线配对不是此客户 HTTP 接口。Powerwall/Gateway 内部总线警告严格遵守。限定仍提供公开 MIT 实现所描述 customer 正常访问的 Powerwall 2 / Backup Gateway 2，实际代际/固件由维护方核验。尚无实物数据，不能声明所有固件或新代兼容。厂商文档未列出完整 API，不等于不能开发独立兼容工具；不主张厂商背书。
- 原始 evcc commit 458a0261dd771587cf944ce4dc2971eade9f9942，根 MIT，LICENSES/exclusions.md 限有排除头的文件；meter/powerwall.go 无排除头，模板无排除头。andig/go-powerwall v0.3.0 commit 0a34cde87f24d4e2012d70c8c82eb532f683845c，MIT。精确现有 reference 许可证逐字核对；保留原有 SDK/依赖及 MIT notices、追加 x/net x/sync PATENTS。未复制或导入第三方接口实现。
- 该独立实现 customer HTTPS 登录固定 force_sm_off=false，读 aggregates 与 SOE；只给用户提供实际授权密码的输入框，不提供默认、贴纸推算、猜测、恢复、安装员或 App 私有密钥，不打开不可信 HTTPS、不教替代网络路由。证书必须使用管理员独立可信核对的 PEM 和正常 hostname/IP SAN 校验。没有设备设置或储能控制、没有厂商内部通信。
- 403 及登录 401/403 或重复 401 明确拒绝后停止此连接配置自动登录；单次 401 会话恢复最多一次。未提供 SOE 的 404/501 不伪造电池 SOC，不发现该电池，已绑定电池离线；有效 grid/pv 仍独立上报。明确拒绝状态在 MQTT 暂时失联时每10秒最多尝试恢复离线消息而不再登录上游。不影响普通采集每次最多一次 MQTT 尝试。
- 官方平台候选验收计划：独立 stock v1.4.10 Linux CI，正常原版 Agent，待批准的实际候选架构/镜像和目录；标准合成 HTTPS fixture 自有 CA/正确 SAN，以管理员安装配置 POWERWALL_GATEWAY_CA_B64 输入，不修改正式镜像/系统信任；显式 CIDR、无默认、/0拒绝、非 root，普通服务接入/三个有效角色、站点 ID 稳定及租户绑定凭据、实时历史（真实0和正负）、在线离线、授权拒绝无自动重登、SOE不可用角色隔离、身份错误、解绑后无数据、跨租户拒绝。安装、运行和设备模拟控制证据分开，本项目无控制。无平台测试、无真机、无正式提交。

## 后续安装配置纠正
官方 stock CE service_access.voucher 为 varchar(999)，常见 TLS PEM+其他字段超过限额。正式候选将信任根迁移至 signed catalog env_user POWERWALL_GATEWAY_CA_B64 必填 secret，单张 DER X.509 标准 Base64 <=8192、无换行、无私钥，由管理员独立可信核对；与租户接入点分开，拒绝 voucher 内证书覆盖；正常 TLS 证书链和主机名校验不变。平台测试须实际经标准 Agent/CE secret 流程，不能改生产系统信任。

平台绑定由正常认证服务接入列表管理；确切 active/enabled 才会保留任务，失效/未知行移除。已排队而未开始的过期代绑定跳过，新请求不启动；已发出的只读请求可能结束但旧代不发布。
