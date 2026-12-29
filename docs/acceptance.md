# 本地软件验收记录
适用范围：普通 owner-authorized customer 的旧版 Powerwall 2 / Backup Gateway 2 只读能源监测。以下是合成 HTTPS 和 SDK 的本地测试记录，不是实际设备或正式 ThingsPanel 平台验收。

- 正负电力及真实0、光伏能量单位换算、SOC、缺字段/无效数据拒绝；
- 正常 TLS 证书链和主机名验证；错误/空凭据、未信任证书和明文拒绝；管理员单行 DER Base64 证书与紧凑 voucher；不允许租户覆盖信任根；
- 明确403或重复401终止该配置，不自动反复登录；独立角色缺失与故障隔离，离线MQTT有限重试；
- SDK 合成管理认证、发现/绑定/解绑、active/enabled状态条件及旧代任务拒绝；
- 实际隔离 loopback MQTT 软件测试，Go race、vet、双 Linux 编译。未连接真实设备或厂商服务。
- 原版平台验收采用合成 HTTPS 设备与官方未修改 Agent，实际结果见下文。


## 2026-12-29 原版平台与精确镜像验收

- [源码原版 ThingsPanel 1.4.10 合成验收](https://github.com/ThingsPanel/thingspanel-connector-powerwall-local/actions/runs/52416900553)：成功。精确源码 9dff33be6d744d6ab78c3ec65fb2dd0852f66c47，Linux AMD64，原版 Agent；四角色电网、光伏、电池、真实零值的发现、绑定、实时/历史、在线及解绑通过；拒绝凭据后离线且停止重登，正常更新获准凭据恢复，另一独立租户不受影响，跨租户读取拒绝。
- [精确源码双架构候选镜像](https://github.com/ThingsPanel/thingspanel-connector-powerwall-local/actions/runs/52418600425)：成功。从上述固定源码构建 AMD64/ARM64，实际拉取并校验 OCI index、子镜像、配置、/app 及许可文件。镜像 `ghcr.io/thingspanel/thingspanel-connector-powerwall-local@sha256:f6cddb719ca50a47632498d274d9bd4843caa8ceeb21f4a5cfce7b3fa94b25ab`。AMD64 配置 sha256:84d4fd9abb14518c0d18d63bc1858b587f447d1db6698cd83aecd302e364e0c5、/app sha256:b589f4acfbace61a36e0340828781dc171106f9e781798410e8b8207415b5504；ARM64 配置 sha256:ec0981ba66b8a2a0e04295d3e7e38845b7bb1a3d418d0417105a4a0c859c65d2、/app sha256:c04fd79be99f2e82efd52e1d21bf504d2ddd2d647fc474ebd0e34511b08d4bf8。
- [精确候选镜像原版平台合成验收](https://github.com/ThingsPanel/thingspanel-connector-powerwall-local/actions/runs/52420349149)：成功。Linux AMD64 实际使用上述原始镜像及其配置和 /app；未重新构建或添加 CA 层。管理员通过正常安装配置提供模拟 Gateway 信任证书，证书及主机名/IP SAN 校验未绕过。明确 CIDR、必填输入、禁止 /0、禁止多行 secret、secret 不在安装 API 回传、非 root 65534:65534、只读根文件系统、10 秒绑定刷新均通过；重复四角色和两租户的完整生命周期及权限拒绝与恢复门槛。
- 上述均使用独立合成设备及隔离测试目录，不代表真实硬件、任何未核对固件、Tesla 官方认证或正式公共签名目录默认安装结果。正式公共签名目录及默认按需安装属于独立验收；真实设备须由所有者批准并确认具体 Gateway 固件及证书/客户权限。
