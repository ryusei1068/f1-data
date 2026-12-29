# F1 ライブタイミング

OpenF1 の公開 API を取得し、gRPC-Go の server-streaming RPC を通じてブラウザへタイミングタワーを配信するローカル開発プロジェクトです。外部 DB やフロントエンドビルド環境は使いません。

## 必要なもの

- Go 1.23 以降
- 過去セッションのキャッシュ取得時のみインターネット接続

## 使い方

一度キャッシュを作れば、次回からは`make up`だけでtimingdとgatewayをまとめて起動できます。

```sh
make cache SESSION=9999
make up SESSION=9999 SPEED=10x
```

ブラウザで `http://localhost:8080` を開きます。`Ctrl-C`で両プロセスを終了します。利用可能なコマンドは`make help`で確認できます。

画面の「スタート」で再生を始めた後、`REPLAY`スライダーをドラッグして離すと、そのセッション時刻へ移動します。前後どちらへも移動でき、シーク後は選択位置から再生が続きます。

## 個別コマンド

セッション一覧を確認します。

```sh
go run ./cmd/f1data sessions -year 2025
```

キャッシュ取得の`-session`には、一覧にある`session_key`を指定します。年（例: `2025`）はsession keyではありません。データが存在しない個別エンドポイントは空データとして扱います。

OpenF1 の session key を使ってキャッシュします。5種のイベントに加えて drivers、session_result、stints、Grand Prix／開催地情報も保存します。

```sh
go run ./cmd/f1data cache -session 9999
```

timingd（OpenF1 cache replay + gRPC server）を起動します。

```sh
go run ./cmd/timingd -cache data/session-9999.json -speed 10x
```

別のターミナルでgateway（gRPC client + WebSocket/静的ファイル server）を起動します。

```sh
go run ./cmd/gateway
```

`http://localhost:8080` を開き、「スタート」を押すとリプレイが始まります。速度はtimingd側で `1x`、`10x`、`60x`、`burst` から指定します。gRPCは `:50051`、ブラウザ向けHTTP/WebSocketは `:8080` で待ち受けます。

gatewayはtimingdのgRPC streamを受け、状態snapshotを1秒ごとにWebSocketでブラウザへ送ります。画面には現在のタイミングタワーとラップごとの順位推移を表示します。`10x`はセッション時間を10分の1に縮めて再生するため、9839のような約2.5時間のレース全体は完了まで約15分かかります。すぐに全件を確認する場合は`SPEED=burst`を指定します。
9839キャッシュでは最初の完了ラップがセッション時刻約3,496秒にあります。`10x`では折れ線が最初に伸び始めるまで約5分50秒かかりますが、初期順位はラップ0の点として先に表示されます。

その他、`make build`は3つのGoバイナリを`bin/`へ作成し、`make check`はbuildとvetを実行します。protoを変更したときは`make proto`で生成コードを更新します。

## 現在の実装範囲

- OpenF1 の position、intervals、laps、pit、race_control、drivers、session_result の取得と JSON キャッシュ
- stintsのcompound／タイヤ年齢とmeetingのGP名／開催地／サーキット情報をキャッシュ
- 最新完了ラップのS1／S2／S3タイムを表示
- 気温、路面温度、風向・風速、降雨状況を表示
- セッション相対時刻での正規化、ソート、キャンセル可能な replay producer と bounded channel
- 状態集約、順序ガード、HTTP snapshot、WebSocket timing tower
- gRPC-Go によるtimingd / gatewayの2プロセス構成
- `Subscribe` server-streaming、`GetSnapshot`／`StartReplay`／`SeekReplay` unary。再生はブラウザの「スタート」操作で開始し、タイムラインから任意時刻へ移動可能
- `proto/timing.proto` と生成済みprotobuf/gRPC-Goコード
- `burst` 再生後にキャッシュ内の session_result と最終順位を照合
- ラップ完了時点の順位履歴を保持し、ブラウザでドライバーごとの順位推移を折れ線表示

## ログ

`make up`の端末にtimingdとgateway両方のログが出ます。timingdはキャッシュ内訳、スタート要求、再生進捗、Subscribeの送信数、完了順位照合を記録します。gatewayはSubscribe開始、受信進捗、ブラウザのWebSocket接続・切断、スタート操作を記録します。

## API 仕様

API のパスとフィールドは [OpenF1 API docs](https://openf1.org/docs/) に合わせています。OpenF1 は無償・API キー不要ですが、ライブセッションの差分ポーリングは未実装です。開発ループでは一度取得したキャッシュを使います。
