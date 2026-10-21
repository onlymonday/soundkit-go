# SoundKit Go V1 技术实现说明

SoundKit Go 是面向 Go 服务端开发者的纯 Go 音频处理库。V1 模块路径为 `github.com/onlymonday/soundkit-go`，不依赖 FFmpeg、CGO 或本机原生库。

## 设计目标与范围

- 按文件内容识别受支持的音频格式，不要求调用方根据扩展名分流。
- 将输入解码为交错的 PCM16 帧块，通过统一 API 执行音频操作。
- 常规处理按固定大小的数据块流式进行，避免将完整录音载入内存。
- V1 读取 PCM16 WAV 和 MPEG1/MPEG2 Layer III MP3，所有处理结果写为 PCM16 WAV。
- 不隐式重采样；拼接输入的采样率或声道数不一致时返回错误。

## 处理架构

### 解码

`OpenDecoder` 探测输入内容并返回 `PCMReader`。解码器提供采样率、声道数、已解码帧数和时长等信息，并以帧为单位读取交错 PCM16 样本。

WAV 解码限定为 16 位 PCM。WAV 解码需要 seek，因此不可 seek 的输入会暂存到临时文件。MP3 解码支持 MPEG1/MPEG2 Layer III、开头的 ID3v2 和结尾的 ID3v1 标签；解码器输出双声道 PCM，包括单声道 MP3 输入。MP3 帧数和时长在解码过程中统计。

### 操作与输出

时间区间按起始包含、结束不包含处理，时长换算帧索引时向下取整。拼接支持硬连接和线性交叉淡化；增益会限制在有符号 16 位范围。淡入淡出通过重复解码应用包络，静音操作按分析窗口计算 RMS。

所有输出使用 PCM16 WAV 写入器。由于 WAV 文件头需要在完成后更新，输出 writer 必须支持 seek。按时长或静音分段时，调用方通过输出工厂接收每个片段对应的 writer，并负责关闭它们。

### 流与资源所有权

库不会关闭调用方提供的输入 reader、输出 writer 或输出工厂返回的 writer。解码和处理器只释放自己创建的临时文件。对于需要重复读取的操作，不可 seek 的输入可能被暂存到磁盘。写入开始后发生错误时，输出文件可能不完整，应由调用方丢弃。

## API 能力

- `OpenDecoder`、`Inspect`：打开解码器并检查完整音频元数据。
- `ConvertToWAV`：将受支持的输入转换为 PCM16 WAV。
- `Trim`、`SplitByDuration`：按时间裁剪或分段。
- `Concat`：拼接兼容输入，可配置交叉淡化。
- `AdjustGain`、`FadeIn`、`FadeOut`：调整音量和应用线性淡化。
- `DetectSilence`、`RemoveEdgeSilence`、`SplitOnSilence`：检测、移除或按静音分段。

静音检测默认值为 `-40 dBFS` 阈值、`500 ms` 最短静音、`10 ms` 分析窗口和 `100 ms` 保留边缘。调用方可以覆盖这些参数。

## 源码布局

项目使用一个根目录 `audio` 包，按职责拆分文件：

- `audio.go`、`pcm.go`：公共类型、错误、PCM 帧与块处理工具。
- `decode.go`、`wav.go`、`mp3.go`、`spool.go`：格式探测、解码适配和不可 seek 输入暂存。
- `inspect.go`、`trim.go`、`concat.go`、`effects.go`、`silence.go`：音频操作。
- `*_test.go`、`testdata/`：单元、集成、流式行为测试和音频样例。

## 后续迭代

V1 暂不支持 WAV 浮点、压缩 WAV、其他 WAV 位深、MPEG2.5、MP3 编码或 MP3 输出。后续版本可根据用户需求和技术评估决定是否扩展格式支持、增加 MP3 编码或替换编解码依赖；这些能力不属于 V1 的承诺范围。
