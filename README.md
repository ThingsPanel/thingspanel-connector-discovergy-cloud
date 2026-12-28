# Discovergy / inexogy 云端电表 P009（只读）
免费插件，支持电网和光伏表。Discovergy 品牌更名 inexogy，正式公共 API 当前文档为 HTTPS OAuth2，明确支持客户自有数据集成。本独立插件只读取用户已获授权的 meterId；不使用早期 BasicAuth、OAuth1 私有绕过、写控制、网址自定义。
- 官方 API https://api.inexogy.com/docs/ 及 https://api.inexogy.com/openapi/swagger.json；官方字段 https://api.inexogy.com/docs/Obis_code_mapping.csv。
- 官方 FAQ https://www.inexogy.com/faq/ 允许将测量数据集成到自己的系统；https://www.inexogy.com/discovergy/ 确认品牌变更。API 服务权利、费用和数据保护依用户自身合同，插件永久免费不承诺厂商服务免费、平台不转售客户数据。
- 固定 TP819 来源 EVCC 458a0261dd771587cf944ce4dc2971eade9f9942 meter/discovergy，独立参考其功率 mW 除1000、PV 显式符号反转，MIT 许可留存；总电量采用当前官方 meterId 对应 kWhScalingFactor，不硬编码历史 1e10。
## 配置
使用本人获授权的 inexogy 账号（user/password）、实际 meter_id（官方 /meters 返回的 meterId）、usage=grid 或 pv。仅向官方固定 idp.inexogy.com 请求文档规定 public-api-direct OAuth token，向 api.inexogy.com 读取 /meters 与 /last_reading。标准 HTTPS、证书/主机验证、禁止重定向；管理员 INEXOGY_ALLOWED_CIDRS 需允许已确认官方服务地址，DNS 全响应验证。租户凭据不得明文写入日志或模板。设备身份哈希 meterId+usage，不发布账号/地址/序列号。单进程串行访问，官方每出口 IP 一个并发连接；如多个实例共用公网出口需限制到一个实例。30秒最短轮询，默认60秒，超时15秒。401 只一次重新授权，失败/拒绝后退避；无访问权限不猜测。用户/密码必须明确授权。
## 字段
grid_power_w 或 pv_power_w（后者在应用配置明确反转），import_energy_kwh、export_energy_kwh（分别为物理电表正/负有功电量；缺失值不补零）；observed_at 采样时间。真实零有效；错 meter、无缩放因子、5分钟过旧或未来时间、缺功率/错误响应均拒绝。PV 方向需现场确认，不推导发电总量。
使用 ThingsPanel 官方签名目录安装 1.0.1；使用表单、发现、绑定、采集、重连与解绑。服务端是只读，控制拒绝。请使用获授权的实际账号，并确认设备/服务兼容性。正式镜像不含测试信任根或凭据；保持 TLS 证书验证。

## 正式安装要求

管理员必须在 INEXOGY_ALLOWED_CIDRS 填写精确获准设备或 API 地址的 CIDR，无默认值，不允许 /0 或平台管理网络。正式镜像以非 root UID:GID 65534:65534 运行，绑定按 5s 刷新。
