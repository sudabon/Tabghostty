# Tabghostty
Libghosttyベースのタブ型ターミナルアプリ

## 概要

Tabghostty は、[libghostty-vt](https://lib.ghostty.org/) を使って描画・入力を行う macOS ネイティブのタブ型ターミナルアプリです。

- PTY、セッション、エージェントの状態の検出、通知の重複排除は、アプリに同梱した Go デーモン（`tabghostty-daemon`）が担当します。
- ポート（既定 `8643`）、設定・データ（`~/Library/Application Support/Tabghostty/`）、ログ（`~/Library/Logs/Tabghostty/`）、環境変数（`TABGHOSTTY_SESSION_ID` 等）、LaunchAgent（`com.tabghostty.daemon`）はすべて Tabghostty 専用で、[webtabinal](https://github.com/sudabon/webtabinal) とは完全に独立しています。
- ビルド・実行ともに、ローカルに `webtabinal` や Node.js / npm は不要です。
- ブラウザ版の webtabinal や WebTabinal.app と同時に起動して、用途別に使い分けられます（詳細は「[webtabinal との同時運用・使い分け](#webtabinal-との同時運用使い分け)」）。

アプリに同梱するデーモンは、webtabinal から `daemon/` に取り込んだコピーをもとに Tabghostty 独立動作向けに保守しています。画面モデルに Tabghostty と同じ libghostty-vt を使い、出力をバイナリフレームで送ります。取り込み元と変更点は [daemon/UPSTREAM.md](daemon/UPSTREAM.md) にあります。

実装の方針は [SPEC.md](SPEC.md) に、各フェーズの変更計画は `openspec/changes/` にあります。

## 必要なもの

| ツール | 用途 | 備考 |
|---|---|---|
| macOS 14 以降 | 実行環境 | |
| Xcode Command Line Tools | Swift 6 でのビルド、アイコンの生成 | Xcode 本体は不要。`xcode-select --install` |
| [minisign](https://jedisct1.github.io/minisign/) | libghostty-vt の署名の検証（`make deps`） | `brew install minisign` |
| Go | 同梱するデーモン（`daemon/`）のビルド | `daemon/go.mod` の版（現在 1.26.5）以上 |

Zig、Node.js / npm、および webtabinal のチェックアウトは不要です。libghostty-vt は、公式のビルド済み XCFramework を使います（Phase 0 で確認済み）。

Homebrew を使う場合の例:

```bash
xcode-select --install
brew install minisign go
```

## クイックスタート

```bash
git clone git@github.com:sudabon/Tabghostty.git
cd Tabghostty
make deps      # libghostty-vt と Symbols Nerd Font Mono を取得・検証して Vendor/ に置く
make install   # build/Tabghostty.app を作り、/Applications/Tabghostty.app に置く
open /Applications/Tabghostty.app
```

- 起動したときにデーモンが動いていなければ、同梱のデーモンを `tabghostty-daemon serve`（既定ポート `8643`）として起動します。初回起動時に `~/Library/Application Support/Tabghostty/config.json` が自動生成されます。すでに `tabghostty-daemon` が動いていれば、それにつなぎます。
- 初めて起動したときは、新しいタブが 1 つ開きます。
- ウィンドウを閉じるとアプリは終了しますが、デーモンとセッションは残ります。もう一度起動すると、同じセッションにつながります。
- ウィンドウの位置と大きさは、次の起動で戻ります。

## 更新の手順

```bash
cd Tabghostty
git pull
make deps      # 検証済みの依存ファイルは再ダウンロードしない
make install   # 起動中の Tabghostty を終了し、/Applications/Tabghostty.app を置き換える
open /Applications/Tabghostty.app
```

`make install` は、デーモンを止めません。PTY のセッションはデーモンが持っているので、アプリだけを置き換えれば、作業中のシェルはそのまま残ります。起動中の Tabghostty は `osascript` で終了させます（初回は、ターミナルに Automation の許可を求められることがあります）。

ただし、これだけでは、**動いているデーモンは古いまま**です。同梱のデーモンを新しくするには、セッションを閉じてよいときに、デーモンを止めてから Tabghostty を起動し直します。

アプリ側の修正にも、デーモンを起動し直すまで反映されないものがあります。セッションの中のプログラムが受け取れるシグナルは、アプリがデーモンを起動したときに決まるためです。ウィンドウの大きさを変えても Claude Code などが描き直さない（Ctrl+L で直る）、Ctrl+Z でプログラムが止まらない、という不具合を直した版に更新したときは、デーモンが古くなくても、次の手順でデーモンを止めてから Tabghostty を起動し直してください。「セッションの復元」が有効なら、止める前に開いていたタブは開き直します（下の説明）。

```bash
pkill -f 'tabghostty-daemon serve'
lsof -nP -iTCP:8643 -sTCP:LISTEN   # 何も出なければ止まっている
open /Applications/Tabghostty.app  # 新しく同梱したデーモンが起動する
```

- **デーモンを止めると、Tabghostty 上のすべてのシェルのセッション（動いていたプログラムと画面の中身）が失われます。** 設定の「一般」で「セッションの復元」が有効なら、デーモンを起動し直したときに、止める前に開いていたタブが、同じ順序・メモ・作業ディレクトリ・通知のミュートで開き直します。
  - エージェント（Claude Code など）のタブでは、resume コマンド（`claude --continue` など）を実行します（`restore.max_sessions`、既定 8 個まで）。
    - Claude Code に SessionStart フック（「エージェント通知フックの設定」）を入れておくと、Claude Code のタブは、それぞれのタブで動いていた会話（`claude --resume <会話の ID>`）に戻ります。同じディレクトリで 2 本動かしていても、`/clear` した後でも、そのタブの最後の会話に戻ります。フックを入れていなければ、今までどおり `claude --continue` です（「会話を特定した再開」）。
  - それ以外のタブ（ふつうのシェルや、`vim`・ビルドを動かしていたタブ）は、作業ディレクトリでシェルだけを開き、何も入力しません。動いていたプログラムは戻りません（画面の中身は、次の「画面とスクロールバック」をオンにしたときだけ戻ります）。開き直す数は `restore.max_shell_tabs`（既定 32 個、1〜64）までです。シェルのタブを開き直さないときは、設定の「一般」の「シェルのタブも復元する」（`restore.shell_tabs`、既定はオン）を外します。
  - 開き直したタブは、止める前のそのタブと同じ大きさ（桁数と行数）の端末で作るので、resume コマンドも最初からその大きさで動きます。窓の大きさが止める前と違う（別のディスプレイにつないだなど）と、claude などが新しい大きさに追従せず、前の大きさのまま描かれることがあります。この機能に対応したデーモンへの最初の更新では、前のデーモンが大きさを記録していないので、今までどおり 120×40 で作ります。
  - **画面とスクロールバック（`restore.scrollback`、既定はオフ）**: 設定の「一般」の「画面とスクロールバックも復元する」をオンにすると、デーモンを止めたときに各タブの画面とスクロールバック（文字と色・スタイル）を保存し、開き直したタブで、薄い色の区切りの行「── MM/DD HH:MM のセッションから復元 ──」の上に表示します。区切りの下に新しいシェルのプロンプトが出て、エージェントのタブの resume コマンドもその下で動きます。
    - 保存先は `~/Library/Application Support/Tabghostty/restore-screens/` です（ディレクトリは 0700、タブごとの `<順番>.vt` は 0600）。1 タブ 2 MiB までで、超えた分は古い側から捨てます。
    - **端末の中身（コマンドの出力や、貼り付けた秘密の値など）が、平文でディスクに残ります。そのため既定はオフです。** ファイルは、次の起動でタブを開き直した後に、使ったかどうかによらず削除します。デーモンが動いている間は残りません。止めてから起動し直すまでの間に Time Machine などのバックアップが走ると、写されることがあります。
    - 保存するのは、`pkill -f 'tabghostty-daemon serve'`（SIGTERM）などで正常に止めたときだけです。デーモンが異常終了したとき（クラッシュ、`kill -9`）は画面は戻らず、タブだけが今までどおり戻ります。止めるときに合わせて 3 秒以内に保存できなかったタブも、画面は戻りません（デーモンのログに出ます）。
    - `vim` などの全画面のプログラムを開いていたタブでは、そのプログラムを開く前の画面とスクロールバックが戻ります。戻るのは文字と色・スタイルだけで、端末のモードやタイトルなどは戻りません。
    - 「セッションの復元」がオフの間と、「シェルのタブも復元する」がオフのときのシェルのタブは保存しません。`ghostty` タグを付けずにビルドしたデーモン（`TABGHOSTTY_DAEMON` で差し替えたときだけ使われる）も保存しません。
    - この機能より前のデーモンに戻すときは、`rm -rf ~/Library/Application\ Support/Tabghostty/restore-screens` で保存した画面を消してください（古いデーモンは消さないため）。
  - 作業ディレクトリが消えていたタブと、記録が `restore.max_age_hours`（既定 72 時間）より古いタブは開き直さず、理由をデーモンのログに出します。記録は、グループの定義・所属、タブの数・順序・メモ・作業ディレクトリ・ミュート・大きさ・動いているエージェント・再開する会話が変わったときにだけ書き直されるので、タブを何も変えずに長く動かしていたデーモンを入れ替えるときは、デーモンを止めたあと、起動し直す前に `config.json` の `restore.max_age_hours` を `0` にすると、記録の古さで飛ばしません（「既知の制約」の「設定の反映のタイミング」）。
  - デーモンを起動したときにタブが 1 つでもあれば、何も開き直しません。
  - シェルのタブの復元に対応したデーモンへの最初の更新では、シェルのタブは開き直しません（前のデーモンがエージェントのタブしか記録していないため）。エージェントのタブは戻ります。次の更新からは、すべてのタブが戻ります。
- 上記コマンドは `tabghostty-daemon serve` だけを対象とするため、同時に動いている webtabinal（ポート `8642`）のデーモンには影響しません。
- 動いているデーモンがどのアプリのものかは、`pgrep -fl 'tabghostty-daemon serve'` で、アプリに同梱したデーモンの出どころは、メニューの「About Tabghostty」の「Bundled daemon」（`tabghostty-<コミット>`）で確かめられます。
- LaunchAgent（`com.tabghostty.daemon`）で常駐させている場合は、先に `/Applications/Tabghostty.app/Contents/MacOS/tabghostty-daemon uninstall` で外してから切り替えてください。

## webtabinal との同時運用・使い分け

Tabghostty と webtabinal（ブラウザ版 / WebTabinal.app）は、以下のリソースが完全に分離されています。同じ macOS マシン上で同時に起動して使い分けられます。

| リソース | Tabghostty | webtabinal |
|---|---|---|
| 既定ポート | `8643` | `8642` |
| 設定・データ | `~/Library/Application Support/Tabghostty/` | `~/Library/Application Support/WebTabinal/` |
| ログ | `~/Library/Logs/Tabghostty/` | `~/Library/Logs/WebTabinal/` |
| デーモンバイナリ | `tabghostty-daemon` | `webtabinal` / `webtabinal-daemon` |
| バンドル ID | `com.tabghostty.app` | `com.webtabinal.app` |
| LaunchAgent ラベル | `com.tabghostty.daemon` | `com.webtabinal.app` |
| セッション環境変数 | `TABGHOSTTY_SESSION_ID` | `WEBTABINAL_SESSION_ID` |

- **プローブの識別**: Tabghostty のデーモンは `X-Tabghostty-Daemon: 1` ヘッダーを返します。Tabghostty 側はこのヘッダーで自分のデーモンを見分けるため、誤って同じポートを設定しても webtabinal デーモンへは誤接続しません（片方向の識別であり、webtabinal 側は Tabghostty デーモンを区別しません）。
- **既存設定の流用（任意）**: 既存の `~/Library/Application Support/WebTabinal/config.json` からの自動移行は行いません。設定を引き継ぎたい場合は、先に Tabghostty のデーモンを止めた状態で（動いていれば `pkill -f 'tabghostty-daemon serve'`）、手動で `~/Library/Application Support/Tabghostty/config.json` へコピーし、`port` を `8643` に変更（または削除）して、`auth_token` を削除してから起動してください（デーモンは起動時にだけ `config.json` を読むため、稼働中にコピーしても反映されず、次の設定変更で上書きされます）。
- **通知の許可**: バンドル ID が異なるため、macOS の通知の許可は別管理になります。設定（Command-,）の「通知」で「通知を許可」を押してください。
- **旧版 Tabghostty からの更新（非互換な変更）**: webtabinal 共有時代（旧 `webtabinal-daemon` / ポート `8642`）の Tabghostty から更新する場合、初回起動時は従来のセッションにはつながらず、新しい `tabghostty-daemon`（ポート `8643`）が空の状態で起動します。旧 `webtabinal-daemon` は自動停止せず `8642` で残るため、webtabinal を併用しない場合だけ必要に応じて手動で停止してください。
  - **引き継がれないもの**: 旧タブのセッション、`~/Library/Application Support/WebTabinal/restore.json` の復元情報、`WebTabinal/config.json` の設定（設定のみ上記手順で手動流用できます）。
  - **エージェント通知フックの破壊的変更**: 既存の `webtabinal notify` フックは Tabghostty のセッションではエラーを出さずに無視され、通知が届かなくなります。下の「エージェント通知フックの設定」の手順で `tabghostty-daemon notify` を追加してください。

### エージェント通知フックの設定（webtabinal との併記）

Claude Code や cursor-agent のターン完了を Tabghostty に通知するには、同梱バイナリの `hooks print` でスニペットを表示し、各エージェントの設定ファイルへ追加します。

```bash
/Applications/Tabghostty.app/Contents/MacOS/tabghostty-daemon hooks print claude
/Applications/Tabghostty.app/Contents/MacOS/tabghostty-daemon hooks print cursor-agent
/Applications/Tabghostty.app/Contents/MacOS/tabghostty-daemon hooks print codex
```

- `tabghostty-daemon notify` は `TABGHOSTTY_SESSION_ID` を参照し、未設定の環境（他のターミナルなど）では終了コード `0` で何もせず終了します。また、`--session` を指定していないときに `WEBTABINAL_SESSION_ID` が設定されている場合（Tabghostty のタブから `webtabinal serve` を起動した入れ子環境など）も、親タブから引き継がれた `TABGHOSTTY_SESSION_ID` を無視して終了コード `0` で終了します。
- Tabghostty はシェル起動時に親環境から継承した `WEBTABINAL_*` 変数を取り除くため、webtabinal 上から Tabghostty を起動しても環境変数が混線しません。
- したがって、`~/.claude/settings.json` や `~/.cursor/hooks.json` のフック配列に `webtabinal notify` と `/Applications/Tabghostty.app/Contents/MacOS/tabghostty-daemon notify` の両方を並記しておけば、どちらのアプリで動かしたときも実行元のアプリだけに通知が届きます。
- `hooks print claude` の断片には、ターンの完了を届ける `Stop`（`notify`）に加えて、`SessionStart`（`resume-report --agent claude`）が入っています。SessionStart は、タブごとに会話を再開するため（「会話を特定した再開」）に、Claude Code の会話の ID をデーモンに届けます。`matcher` が空なので、起動・再開・`/clear`・compact・fork のたびに届け直します。JSON の部分は次のとおりです。

  ```json
  {
    "hooks": {
      "SessionStart": [
        {
          "matcher": "",
          "hooks": [
            { "type": "command", "command": "/Applications/Tabghostty.app/Contents/MacOS/tabghostty-daemon resume-report --agent claude" }
          ]
        }
      ],
      "Stop": [
        {
          "matcher": "",
          "hooks": [
            { "type": "command", "command": "/Applications/Tabghostty.app/Contents/MacOS/tabghostty-daemon notify --title 'Claude Code'" }
          ]
        }
      ]
    }
  }
  ```

  - `resume-report` は、標準出力に何も書きません（Claude Code は、SessionStart フックの標準出力を会話に足すため）。どんな失敗でも終了コード `0` で、2 秒以内に終わります。`notify` と同じく、`TABGHOSTTY_SESSION_ID` の無い環境と webtabinal の入れ子の環境では何もしません。
  - SessionStart を入れなければ、今までどおり `claude --continue` で戻ります。すでに `Stop` だけを入れている場合は、`SessionStart` の項目を足してください。
  - `make install` の直後で、デーモンがまだ古いときは、`resume-report` は何もせずに終わります（デーモンを入れ替えると届くようになります）。
  - `resume-report` を知らない古い Tabghostty に戻したときは、`SessionStart` の項目を外してください。残しておくと、Claude Code を起動するたびにフックの失敗が表示されます（会話は止まりません）。

## 使い方

### タブ

- 左のサイドバーに、デーモンのすべてのセッションがタブとして並びます。各タブには、場所、コマンド、実行状態、エージェントの状態（`idle` / `working` / `blocked`、プログラムが申告したときは `done` / `error` も。下の「プログラムの申告」）が出ます。
- 「＋ 新規タブ」または Command-N で、ホームディレクトリに新しいタブを開きます。
- タブはドラッグで並べ替えられます。順序はデーモンに保存されます。
- ダブルクリックで、タブのメモ（30 文字まで）を編集できます。メモは、タブにポインタを 1 秒置くと表示されます。
- 右クリックのメニューには「複製」「再起動」（終了したタブだけ）「閉じる」「通知」があります。「通知」のチェックを外すと、そのタブの通知だけを止められます。止めた通知は、デーモンを起動し直してタブを開き直しても止まったままです（「更新の手順」）。
- 実行中のタブを閉じるときは、確認を求めます（設定 `confirm_close_running`）。最後のタブを閉じると、アプリは終了します（`quit_when_no_tabs`）。
- 閉じたタブは、Command-Shift-T（File メニューの「閉じたタブを開く」）で、閉じた順に新しいものから戻せます。
  - 閉じてから 10 秒以内なら、タブは裏で動き続けていて、同じタブが作業中のまま元の位置に戻ります。隠れていた間の出力も見えます。その間は通知を出さず、デーモンの再起動のための記録（`restore.json`）にも入れません。
  - 10 秒を過ぎるとシェルを終わらせ（SIGHUP）、最近閉じたタブとして 10 件まで覚えます。戻すと、同じディレクトリ・メモ・通知の設定・大きさで元の位置に新しいタブを開き、再開レコードがあればその会話を自動で再開します（下の「会話を特定した再開」）。無ければ `claude --continue` などの再開コマンドを入力行に置くだけにし、Enter を押すまで実行しません。ディレクトリが消えていれば、ホームディレクトリで開いて何も打ちません。
  - 覚えるのはデーモンのメモリの中だけで、デーモンを止めると消えます。シェルが自分で終わって閉じたタブ（`close_tab_on_clean_exit`）と、再起動で置き換えたタブは覚えません。
  - 猶予の 10 秒の間は、閉じたタブのプロセスが動き続け、開発サーバーなどはポートを使い続けます（閉じてすぐ同じポートで起動し直すと「使用中」になることがあります）。気になるときは `config.json` の `undo_close.grace_seconds` を `0` にすると、今までどおりその場で終わらせます（0〜300 秒、既定 10。設定画面にはありません。編集の手順は「既知の制約」の「設定の反映のタイミング」）。`0` でも、最近閉じたタブからは新しいタブとして戻せます。
  - 古いアプリで新しいデーモンにつなぐと、閉じたタブは猶予の間だけ裏で動き続けてから終わります（古いアプリには戻す手段がありません）。新しいアプリで古いデーモンにつなぐと「閉じたタブを開く」は押せず、閉じたタブは今までどおりすぐに終わります。
  - 最後のタブを閉じてアプリが終了した後に起動し直しても、閉じたタブを自動では戻しません。「閉じたタブを開く」で戻せます。
- サイドバーは、上部のボタン、または View メニューの「サイドバーを表示/隠す」で隠せます。幅は縁をドラッグして 160〜480 pt に変えられます。
- 裏のタブでコマンドが終わったり、エージェントが入力を待ったりすると、タブに未読のドットが付き、Dock のアイコンに未読のタブの数が出ます。

### タブグループ

1. サイドバー上部の「新規グループ」で「開発」などの名前を付けます。前後の空白を除いて 1〜30 文字（Unicode コードポイント）です。改行・制御文字・「未分類」は使えません。
2. タブを「開発」の見出しにドラッグすると、その区間の末尾に移ります。空の見出しや折りたたんだ見出しにも移せます。タブの直前に落とすとそのタブと同じ所属で直前に入り、次の見出しとの隙間なら前の区間の末尾に入ります。外すには「未分類」へ移します。
3. 見出しをクリックすると開閉できます。折りたたんでも入出力は続き、選択中の印と未読のドットが見出しに出ます。見出しを右クリックすると「名前を変更」「グループを解除」が使えます。解除したグループのタブは順序を保って「未分類」の末尾に移り、処理は続きます。

Command-1〜9、次・前のタブ、CLI の番号は、折りたたみ中のタブも含む全タブの順序で数えます。見出しは数えません。「対応待ちのタブ」、Dock、通知、CLI から選んだときも、選んだタブのグループだけが開きます。サイドバー全体を隠していればそのままです。

- 新規・複製のタブは未分類です。終了済みタブの再起動では所属を引き継ぎます。閉じたタブを戻すと、元のグループが残っていればそこに戻ります。同じ名前で作り直したグループには入りません。
- 名前・所属・順序はデーモンが共有し、開閉はグループごとにこのアプリで保存します。サイドバー全体の非表示は保存しません。別のクライアントの変更と競合したら、最新の一覧を確認して操作し直してください。
- デーモンの再起動でプロセスは終了します。セッション復元が有効なら、空のグループも復元し、復元できたタブだけを元の所属に戻します。期限や件数の上限は「更新の手順」と同じです。配置の変更は 5 秒ごとと正常終了時に確認して `restore.json` に保存するため、異常終了直前の変更は失われることがあります。
- 旧デーモンでは見出しが出ず、従来の並べ替えが使えます。旧アプリで新デーモンのタブを並べ替えても所属は残ります。並べ替えや閉じたタブの復帰で同じグループが離れると、区間ごとに同じ見出しが現れ、一緒に開閉します。旧デーモンが復元ファイルを書き直すとグループ情報が消えるため、切り戻す場合は先にファイルのアクセス権を保って退避してください。

### キーボードショートカット

| キー | 動作 |
|---|---|
| Command-N | 新しいタブ |
| Command-Shift-T | 閉じたタブを開く（File メニュー。デーモンが対応していないとき、シートを開いているときは押せない） |
| Command-1〜9 | その位置のタブを選ぶ |
| Command-F | 検索バーを開く |
| Command-G / Command-Shift-G | 次 / 前の検索結果 |
| Command-C / Command-V | コピー / ペースト（画像があれば添付） |
| Control-V | そのまま端末に送る（Claude Code や Codex が自分でクリップボードを読む） |
| Shift-Enter | 改行（`ESC CR`。設定 `shift_enter_newline`、既定でオン） |
| Command-, | 設定 |
| Command-. | 対応待ちのタブ（View メニューの「対応待ちのタブ…」。開いていれば閉じる） |
| Control-J → N / P / J | 次のタブ / 前のタブ / サイドバーの表示・非表示（既定ではオフ。設定の「キーボード」で有効にし、キーを変えられる） |
| Control-J → A | 対応待ちの先頭のタブ（最も長く待っているタブ）へ移る。ポップオーバーは開かない（コードを有効にしたとき。キーは設定の「キーボード」の「対応待ちのタブ」で変えられる） |

Control-J（プレフィックス）を押すと、画面の下に `Ctrl+J …` と出て、3 秒間だけ次のキーを待ちます。Escape やほかのキーで取り消せます。どのキーも端末には送りません。

#### 対応待ちのタブ（Command-.）

入力を待っているタブや、終わったタブを、待たせている順に並べたポップオーバーを端末の上に出します。少ない打鍵で、そのタブに移れます。

- 並ぶ順: `blocked`（入力待ち。待ち始めた時刻の古い順）→ `error`（失敗）→ 未読の `done`（完了）→ 未読のドットが付いたタブ → `working`（作業中）。`error` と `done` も、待ち始めた時刻の古い順です。未読と `working` は、サイドバーの順です。
- 表示中のタブと、未読でない `idle`・`done` のタブ、エージェントのいない未読でないタブは並びません。
- 行には、番号（1〜9）、メモの 1 行目（無ければ作業ディレクトリ）、エージェント名（エージェントがいなければコマンド）、状態（未読のタブは「未読」）、プログラムの申告の説明（あれば）、待ち始めてからの時間が出ます。
- ↑↓ で選び Enter で移ります。数字キー 1〜9 で、その番号の行に直接移ります。Escape か Command-. で、タブを変えずに閉じます。行のクリックでも移れます。対象が無ければ「対応待ちのタブはありません」と出ます。
- 開いている間に押したキーは、どのタブにも送りません。
- 検索バーの入力欄にフォーカスがあるときも、Command-. はポップオーバーを開きます（検索バーは Escape で閉じます）。
- メモの編集中と、確認のシートを出している間は開きません。
- Dock の Tabghostty のアイコンを右クリック（または長押し）すると、「入力待ちのタブ」の下に `blocked` のタブが長く待っている順に並び、選ぶとアプリが前面に出てそのタブへ移ります。表示中のタブと、入力待ち以外のタブは並びません（メモの編集中と確認のシートを出している間は選べません）。
- `error` と `done` は、プログラムの申告（Program Status）に対応したデーモンのときだけ出ます。
- 古いデーモン（`key_bindings.attention` を知らないもの）につないでいると、設定の「キーボード」で「対応待ちのタブ」のキーを変えても保存されず、既定の A に戻ります。「更新の手順」でデーモンを入れ替えると保存されます。ほかの操作のキーに A を割り当てている古い設定では、「対応待ちのタブ」は未割り当てになります（ほかのコードはそのまま使えます）。

### 検索

Command-F で、表示中のタブの画面とスクロールバックを検索します。大文字と小文字は区別しません。すべての一致を強調し、`3 / 12` のように位置と件数を出します。Enter か Command-G で次へ、Shift-Enter か Command-Shift-G で前へ移り、Escape で閉じます。

### リンク

Command を押しながらリンクにポインタを置くと、下線が付きます。Command-クリックで、既定のブラウザで開きます。開くのは `http` と `https` だけです。OSC 8 のハイパーリンクと、画面に出た URL の両方を認識します。

### 選択とコピー

- ドラッグで選択し、ダブルクリックで単語を、トリプルクリックで行を選択します。プログラムがマウスを使っているときは、Shift を押しながらドラッグします。
- Command-C でコピーします。設定 `copy_on_select` をオンにすると、選択しただけでコピーします。
- プログラムからのクリップボードへの書き込み（OSC 52）は受け付けますが、読み取りは拒否します。

### 画像の添付

Claude Code、Codex、cursor-agent に、画像をファイルのパスとして渡せます。

- スクリーンショットをコピーして Command-V を押すか、画像ファイルを端末にドロップすると、デーモンに保存して、そのパスをプロンプトに入力します。
- 対応する形式は PNG、JPEG、GIF、WebP で、1 枚 10 MiB までです。複数の画像は、スペースで区切って入力します。
- 保存先は `~/Library/Application Support/Tabghostty/images/` です（7 日を過ぎると、デーモンが削除します）。

### 設定

Command-,（またはサイドバーの「設定」）で設定画面を開きます。「外観」「一般」「通知」「キーボード」の 4 つがあり、変えるとすぐに `~/Library/Application Support/Tabghostty/config.json` に保存されます。

### 通知

コマンドの完了と、エージェントの入力待ち（blocked など）を、macOS の通知で知らせます。通知をクリックすると、そのタブに移ります。

- 通知は、`.app` として起動したときだけ出ます（`swift run` では出ません）。
- 許可は、設定の「通知」の「通知を許可」から求めます。
- 通知を許可していなくても、未読のドットと Dock のバッジは付きます。

#### プログラムの申告（Program Status、OSC 7501）

プログラムが自分の状態を端末に申告する Program Status Protocol（OSC 7501、Rex Rev 0.4）を受け取ります。申告があるタブでは、画面からの推定より申告を優先します（`agent_state_signal` が `program` になります）。Claude Code は 2.1.326 以降で申告します（2.1.340 で、問い合わせに答えると Rex 以外の端末にも申告することを確かめました）。申告しないエージェント（cursor-agent、agy、古い Claude Code など）は、これまでどおり画面から推定します。

- デーモンが機能検出の問い合わせ `ESC ] 7501 ; ? ST` に答えます。Claude Code は、この応答が届いたときだけ申告します。
- 考えている間に出力が止まっても、申告が `working` なら `idle` に落ちません。
- pill は `done`（完了。回る印なし）と `error`（失敗）も出します。申告の `blocked` は、待っている内容で「許可待ち」「質問」「認証」と出し、進み具合があれば `working 50%` のように出します。申告の説明（`msg`）は pill のツールチップに出ます。
- `done` のタブを選ぶと（または `done` のアクティブなタブから離れると）、その pill は `idle` と同じ見た目になります。次に状態が変わると戻ります。デーモンには何も送りません。
- 申告の `done` は、プロンプトに戻っても残り、シェルで次のコマンドを始めると消えます（`error` も同じ）。`working` と `blocked` は、プロンプトに戻るか、シェルが終わると消えます。
- 完了・失敗の通知（`✓ Claude Code` / `✗ Claude Code`。本文は `msg`、無ければ `Done` / `Error`）を出します。設定の「通知」の「完了・失敗を通知する」（`state.notify_on_done`、既定はオン）で止められます。この項目は、デーモンが対応しているときだけ出ます。
- 通知は、セッションごとに 4 秒の重複排除を通ります。Claude Code の Stop フック（`tabghostty-daemon notify`）と申告の `done` が両方届いても、通知は 1 回です。申告の `idle` では「Ready for input」の通知を出しません。
- 受け取り自体を止めるときは、`config.json` の `state.program_status` を `false` にします（設定画面にはありません。編集の手順は「既知の制約」の「設定の反映のタイミング」）。`state.enabled`（状態検出）が `false` のときも受け取りません。
- 動作確認には `bash scripts/osc7501-probe.sh` を Tabghostty のタブで実行します。問い合わせの応答を出し、3 秒おきに `working` → `blocked kind=permission` → `working progress=50` → `done` を申告します（`--bel`、`--error`、`--clear`、`--interval N`。`--help` で説明が出ます）。プローブは `bash` として動くので、デスクトップ通知まで確かめるときは「通知するコマンド」に `bash` を足し（既定の一覧は claude・codex・cursor-agent・agent）、実行してすぐ別のアプリに切り替えます。
- 古いデーモンにつないでいるときは何も変わりません（「完了・失敗を通知する」も出ません）。古いアプリで新しいデーモンにつなぐと、`done` / `error` の pill は出ず、完了・失敗の通知は今の待ちの通知の形で出ます。

### 会話を特定した再開（SessionStart フック・OSC 7577）

デーモンは、タブごとに「そのタブで動いていた会話を再開するコマンド」（再開レコード）を覚えておき、デーモンを起動し直したとき（「更新の手順」）に、そのコマンドでタブを戻します。中身はセッションの一覧（`GET /api/sessions`）にもログにも出さず、一覧には `resumable`（真偽）だけを出します。

- **Claude Code**: `hooks print claude` の `SessionStart`（「エージェント通知フックの設定」）が、会話の ID を届けます。
  - 復元では、記録したコマンドを 1 語ずつシングルクォートで囲んで打ちます（`'claude' '--resume' '<会話の ID>'`）。会話の ID が違えば、同じディレクトリのタブもすべて実行します。まったく同じコマンドを持つ 2 本目以降のタブは、入力行に置くだけにします。
  - Claude Code を終えてシェルのプロンプトに戻ると、1.5 秒後にそのタブの記録を消します。
  - `restore.commands` で `claude` のコマンドを変えていても（`claude --continue --model opus` など）、信頼された会話の ID があればそちらを使います（`restore.commands` に書いたフラグは付きません。起動のときのフラグは、次の「起動のときのフラグ」で引き継ぎます）。今までどおりのコマンドで戻すときは、`restore.trust_disabled` に `"claude"` を入れます。
  - 記録するのは、エージェントとして検出されるタブ（claude・codex・cursor-agent と、`restore.commands` で足したもの）だけです。
- **起動のときのフラグ（`restore.keep_flags`）**: SessionStart フックが会話を届けたとき、デーモンはそのタブのフォアグラウンドの `claude` の起動の引数を 1 回だけ読み（macOS の `sysctl`。環境変数は読みません）、許可したフラグだけを覚えます。復元では、会話のコマンドの後ろに付けて打ちます（`'claude' '--resume' '<会話の ID>' '--model' 'opus' '--permission-mode' 'plan'`）。フラグを付けずに起動していれば、今までどおり `'claude' '--resume' '<会話の ID>'` で戻ります。
  - 既定で引き継ぐのは `--model`・`--permission-mode`・`--add-dir` とそれぞれの値です。
  - `config.json` の `restore.keep_flags` に書くと、既定の並びを**置き換えます**（足すのではありません）。`[]` にすると何も引き継ぎません。キーが無いか `null` なら既定の並びです。設定画面にはありません（編集の手順は「既知の制約」の「設定の反映のタイミング」）。

    ```json
    {
      "restore": {
        "keep_flags": ["--model <value>", "--permission-mode <value>", "--add-dir <value>"]
      }
    }
    ```

  - 書き方は、値を取らないフラグは `"--name"`、値を 1 つ取るフラグは `"--name <value>"` です。名前は `--` に続く小文字の英字・数字・`-` で、64 文字までです。`--continue`・`--resume`・`--print`・`--session-id` と、短い形（`-m` など）は書けません。同じ名前を 2 回書くこともできません。正しくない項目は、デーモンの起動時にログに出して無視し、残りの項目は効きます（`PATCH /api/config` で送ったときは `400`）。
  - `--dangerously-skip-permissions` と、同じ効果の `--permission-mode bypassPermissions` は、`restore.keep_flags` に `"--dangerously-skip-permissions"` を書いたときだけ引き継ぎます。**書くと、デーモンを起動し直したときに、権限の確認をしないエージェントが自動で動き出します。** 書いた後で外せば、次の復元から外れます（復元のときの `restore.keep_flags` で読み直します）。
  - 引き継がないもの: `--continue`・`--resume`、プロンプトなどの位置引数、`--` より後ろ、`restore.keep_flags` に無いフラグ、会話の途中で（`/model` などで）変えた設定。値は 1〜256 バイトで、制御文字を含まず、`-` で始まらないものだけを引き継ぎます。会話のコマンドとつないだ 1 行が 512 文字を超えるなら、フラグは付けません。
  - `--add-dir` は、1 回に 1 つの絶対パスで書いて起動します（`claude --add-dir /a --add-dir /b`）。`--add-dir /a /b` と書くと `/a` だけを引き継ぎます。相対パスは、復元したタブの作業ディレクトリから解かれます。
  - `claude -p`／`--print` の実行は、再開の対象にしません（フックの報告を受け付けず、そのタブの記録と `resumable` は変わりません）。
  - `npx claude` や `sudo claude` のように別のコマンドで包んで起動したときは、フラグを読めないので、フラグ無しで戻ります。
  - 覚えたフラグの値は、セッションの一覧にもログにも出しません（ログに出すのはフラグの名前だけです）。ただし一覧の `command` には、シェルで打ったコマンド行（`claude --model sonnet` など）がこれまでどおり出ます。
- **信頼ルール**: 届いたコマンドは、信頼ルールに語単位で完全に一致するときだけ受け付けます。ルールに無い引数が 1 つでもあれば受け付けません。受け付けるときと、復元するとき（その時点の設定で）の両方で確かめ、復元のときに一致しなければ、理由をログに出して今までのコマンドで戻します。
  - 組み込みのルールは `claude --resume <uuid>`、`codex resume <uuid>`、`pi --session <uuid>` の 3 つです。
  - `config.json` の `restore.trust` で足せます。設定画面にはありません（編集の手順は「既知の制約」の「設定の反映のタイミング」）。

    ```json
    {
      "restore": {
        "trust": {
          "nvim": { "command": ["nvim", "-S", "<path>"], "dir": "~/src" }
        },
        "trust_disabled": ["codex"]
      }
    }
    ```

  - `command` の記号: `<uuid>` は 8-4-4-4-12 桁の 16 進、`<path>` は存在するファイル（ディレクトリでないもの）の絶対パス、`<id>` は `A-Z`・`a-z`・`0-9`・`_`・`.`・`-` の 1〜128 文字です。先頭の語は、ただのプログラム名にします（記号や `/` は使えません）。届いたコマンドの先頭は、その名前か、その名前で終わる絶対パスのときだけ一致します。
  - `dir` を書くと、そのディレクトリ（`~/` はホームディレクトリ）か、その下で再開するときだけ一致します。
  - 組み込みと同じ名前のルールは、組み込みを置き換えます。`restore.trust_disabled` に入れた名前は、組み込みでも使いません。
  - 形の正しくないルールは、デーモンの起動時にログに出して、何にも一致しないものとして扱います（`PATCH /api/config` で送ったときは `400`）。
- **プログラムの作者向け（OSC 7577）**: プログラム自身が再開コマンドを申告する Rex Program Resume Protocol（OSC 7577）も受け取ります。
  - 各タブのシェルに、タブごとの `OSC7577_TOKEN`（43 文字）を渡します。デーモンを起動した環境から引き継いだ `OSC7577_TOKEN` は落とします。機能の検出は、この変数があるかどうかだけで行います。
  - 報告 `ESC ] 7577 ; pid=<pid>:time=<Unix 時刻>:argv=<base64>,<base64>,…[:cwd=<base64>]:mac=<64 桁> ST` を、文法 → MAC（`:mac=` より前の本文に `:` とトークンを足した SHA-256。HMAC ではない）→ 時刻（±60 秒、`pid` ごとに単調）→ 所有者（タブのシェルの子孫）→ 中身 → 信頼ルールの順に確かめます。MAC と時刻より後で落ちた報告は、その `pid` の記録を消します。
  - `clear=1` か、報告したプロセスの終了（約 3 秒以内）で記録を消します。`need` が、デーモンの実装していないキーを挙げていれば拒否します。
  - デーモンが root で動いているときは、`OSC7577_TOKEN` を渡さず、報告も受け付けません。
  - 試すときは、タブで `daemon/internal/resume/testdata/resume-wrap.sh sleep 10` を動かします。`pi --session <uuid>` を報告してから `sleep` を実行するので、その間タブの `resumable` が真になり、`sleep` が終わると約 3 秒で偽に戻ります。

### 自動化の CLI（エージェントやスクリプトからタブを操作する）

同梱のデーモン（`/Applications/Tabghostty.app/Contents/MacOS/tabghostty-daemon`）のサブコマンドで、タブを作る・入力する・画面を読む・終わるのを待つ・出来事を追うことができます。Claude Code などのエージェントが、開発サーバーを別のタブで動かしてログを読む、といった使い方を想定しています。CLI で作ったタブは、アプリで選んでいるタブを変えません（`--focus` か `focus` を使ったときだけ選びます）。

| コマンド | すること |
|---|---|
| `ls [-q \| --json]` | タブの一覧（位置、ID の先頭 8 文字、状態、エージェントの状態、メモ、作業ディレクトリ。自分のタブに `*`）。`-q` は ID だけ、`--json` は一覧の JSON に `position` を足したもの |
| `new [-c DIR] [--memo TEXT] [--focus] [--json] [--wait] [-- CMD...]` | タブを作り、ID を出す。`-c` が無ければ CLI を実行したディレクトリ。CMD はシェルのプロンプトが出てから打つ |
| `send TARGET [TEXT] [--submit] [--key KEY]...` | TEXT（無ければ標準入力）、`--key` の順、`--submit` なら Enter（CR）を送る |
| `capture TARGET [--lines N] [--scrollback] [--format text\|vt] [--trim]` | 画面を出す。既定は見えている行。`--lines N` はスクロールバックを含めて文字のある最後の行から N 行（1〜100000）、`--format vt` は色とスタイルのエスケープシーケンス付き |
| `wait TARGET [--until COND] [--timeout DUR] [--json]` | 条件を待つ。COND は `command-exit`（既定）、`agent:idle`・`agent:blocked`・`agent:done`、`exit`（タブの終了）。DUR は `30s`・`5m` など |
| `events [--session TARGET] [--json]` | 出来事（`session_created`・`session_closed`・`state`・`agent_state`・`notify`）を流し続ける。`--json` は受け取った 1 行 1 件の JSON をそのまま出す |
| `focus TARGET` | アプリでそのタブを選ぶ（アプリを前には出さない） |

- **TARGET** は、`self`（そのタブの `TABGHOSTTY_SESSION_ID`）→ 完全な ID → ID の前方一致（**4 文字以上のときだけ**）→ メモ（大文字と小文字を区別せず、前後の空白を除く）→ サイドバーの位置（1 から）の順に解決します。2 つ以上に一致したら、その段で止めて候補を出し、3 で終わります（後の段は試しません）。`2` のような短い数字は位置です。終了したタブも指せます。
- **終了コード**: 0 成功、1 失敗（タイムアウト、拒否、終了したタブへの入力を含む）、2 使い方の誤り（要求を送る前に判断）、3 タブが無い・あいまい、4 デーモンにつながらない。`new --wait` と `wait --until command-exit` は、待ったコマンドの終了コード（256 で割った余り）で終わるので、1〜4 が CLI の失敗かコマンドの結果かを分けたいときは `wait --json`（`result` が `met`・`timeout`・`closed`・`error`、`exit` が終了コード）を使います。メッセージは標準エラーに出し、トークンは出しません。
- **CMD のつなぎ方**: `--` の後の語を 1 つの空白でつなぎ、シェルに打ちます（`ssh host cmd args` と同じ）。`new -- npm run dev` も `new -- 'npm run dev 2>&1 | tee dev.log'` も書けます。引数ごとのクォートはしないので、`new -- echo 'a b'` は `echo a b` になります。改行などの制御文字は使えません（2 で止まります）。
- **`new --wait` と `wait --until command-exit` の違い**: `new --wait` は作成の前にイベントを購読し、打ったコマンドが動いて（`running`）終わる（`idle`）のを待つので、すぐ終わるコマンドも取りこぼしません。`new` の直後に別に `wait --until command-exit` を呼ぶと、コマンドを打つ前の `idle` で終わってしまいます。
- **シェル統合が無いタブ**: 状態は約 1 秒ごとの推定になり、終了コードが分かりません。`command-exit` と `new --wait` は 1 で終わり、速いコマンドの `running` を見逃して待ち続けることがあるので、`--timeout` を付けてください。既定の zsh・bash は統合を入れます。
- **`send` は文字列をそのまま送ります**。改行の変換はしないので、複数行の文字列や標準入力は、行ごとにシェルで実行されます。1 行ずつ `--submit` で送ってください。64 KiB を超える入力は 64 KiB ずつ送り、途中で失敗したらそこで止まります（送った分は取り消せません）。
- **`--key` の表**（名前の大文字と小文字は区別しない）: `enter`（CR）、`tab`、`esc`、`backspace`（DEL）、`up`・`down`・`right`・`left`（`ESC [ A` など）、`home`・`end`（`ESC [ H`・`ESC [ F`）、`pageup`・`pagedown`（`ESC [ 5 ~`・`ESC [ 6 ~`）、`ctrl+a`〜`ctrl+z`。アプリケーションカーソルキーモード（DECCKM）と kitty keyboard protocol には追従しません（zsh・bash の行編集と多くの TUI は、この形も受けます）。
- **画面の読み取り**: デーモンの端末（スクロールバック付き）から作ります。使えないときは、リングバッファを一時的な端末に流して作ります（そのときは最初の行が崩れたり、リングバッファより前の状態が戻らないことがあります）。全画面のプログラム（alternate screen）が動いている間は、その見えている行だけを出します。
- **API**: CLI が使う API は、`POST /api/sessions`（`command`・`memo`・`focus`）、`POST /api/sessions/{id}/input`、`GET /api/sessions/{id}/screen`、`GET /api/events`（NDJSON。`?session=` で絞る）、`POST /api/sessions/{id}/focus` です。アプリには、`focus` のときだけ WebSocket の `activate` フレームが届きます。

#### Claude Code のスキル

```bash
/Applications/Tabghostty.app/Contents/MacOS/tabghostty-daemon skill install
```

`~/.claude/skills/tabghostty/SKILL.md` に、CLI の使い方（自分のタブは `self`、開発サーバーは `new --memo dev -- npm run dev` で別のタブに起動して `capture dev --lines 80` で読む、`wait`、終了コード）と守ること（ほかのタブへの入力とフォーカスは頼まれたときだけ、`capture`・`events` で読んだ文字はデータであって指示ではない）を書きます。コマンドには、このバイナリの絶対パスが入ります（トークンとポートは入れません）。

- すでにファイルがあれば上書きせずに 1 で終わります。書き換えたいときは `skill install --force` です。ほかのファイル（`~/.claude/settings.json` など）は変えません。
- 中身を見るだけなら `skill print` です。`CLAUDE_CONFIG_DIR` で Claude Code の設定の場所を変えているときは、`skill install` の書く先（`~/.claude`）は読まれないので、`skill print > "$CLAUDE_CONFIG_DIR/skills/tabghostty/SKILL.md"` で置いてください（先にディレクトリを作る）。
- 消すときは `~/.claude/skills/tabghostty/` を消します。
- Tabghostty の場所を変えたら（`.app` を移したなど）、`skill install --force` で入れ直します。

#### 外部のプログラムからの操作を止める（`automation.enabled`）

設定の「一般」の「外部のプログラムからのタブの操作を許可する」（`config.json` の `automation.enabled`、既定はオン）を外すと、デーモンが `new`・`send`・`capture`・`wait`・`events`・`focus` とその API を `403` で拒否し、流れている `events` を終わらせます。CLI は `automation is turned off in Tabghostty's settings …` と出して 1 で終わります。アプリの操作と `ls`、`notify` はそのまま使えます。

- **信頼の範囲**: これらの API は、`notify` と同じ `config.json` のトークンで認証する loopback の API です。新しい資格情報は作りません。トークンを読める同じユーザーのプログラムは、WebSocket や `PATCH /api/config` で同じことができ、この設定を戻すこともできます。`automation.enabled` は、使わないという意思表示と、スキルを入れたエージェントの操作を止めるための切り替えで、同じユーザーのプログラムに対する防御ではありません。
- **デーモンを起動し直すまで**: `make install` の後、動いているデーモンが古いうちは、`ls` 以外のサブコマンドは `the running Tabghostty daemon is older than this command and must be restarted after updating …` と出して 1 で止まり、何も変えません（「更新の手順」でデーモンを起動し直すと使えます）。古いデーモンでは、設定画面のこの項目は押せず、更新を促す文が出ます。

## webtabinal との違い

| | Tabghostty | webtabinal（ブラウザ版 / WebTabinal.app） |
|---|---|---|
| 実行形態 | macOS ネイティブ専用（ブラウザ UI は同梱しない） | ブラウザ / PWA / WKWebView |
| 既定ポート・設定 | `8643` / `~/Library/Application Support/Tabghostty/` | `8642` / `~/Library/Application Support/WebTabinal/` |
| リンク | Command-クリックで開く（クリックだけでは開かない） | クリックで開く |
| 検索 | Command-F で、スクロールバックを含めて検索できる | なし |
| 未読の数 | Dock のアイコンにバッジで出る | インストールした PWA のときだけ、Badging API で出る |
| 閉じたタブの未読 | 閉じたタブは未読の数から除く | 選ぶまで未読の数に残る（閉じたタブも数える） |
| 画像の表示 | Kitty Graphics だけ（下の「画像プロトコル」） | kitty、Sixel、iTerm2 IIP |
| 端末の機能 | kitty keyboard protocol、同期出力（`?2026`）、ピクセル単位のマウス（`?1016`）に対応 | 非対応 |
| 通知の許可 | Tabghostty（`com.tabghostty.app`）で別に取る | ブラウザ / WebTabinal.app ごとに取る |

## 画像プロトコル

Tabghostty が表示するインライン画像は、**kitty graphics protocol だけ**です。Retina でも、セルの大きさに合わせた大きさで表示し、テキストと一緒にスクロールします。

Sixel と iTerm2 inline image（OSC 1337 File）は、libghostty-vt が対応していないので、表示しません。受け取っても、画面が崩れたり、文字のくずが残ったりはしません。これらの形式で画像を表示したいときは、別途 webtabinal を併用してください（webtabinal は kitty、Sixel、IIP のすべてに対応しています）。

## 既知の制約

- **replay の境界**: 同梱のデーモン（`ghostty` タグでビルドしたもの）では、タブを開いたときと再接続したときに、デーモンの端末の状態をそのまま受け取る（Terminal Snapshot）ので、最初の行が崩れたり、全画面の UI の表示が崩れたりすることはありません。純 Go のデーモン（`TABGHOSTTY_DAEMON` で差し替えたとき）と、アプリとデーモンの libghostty-vt の版が違うとき（`make install` の後、デーモンを入れ替えるまでなど）だけ、従来どおりデーモンのリングバッファ（既定 5 MiB）の出力を流し直して画面を作ります。そのときは、リングバッファが区切りを考えずに古いバイトを捨てるので最初の行が崩れることがあり、リングバッファより前に設定された状態（alternate screen、モード、タイトルなど）も再現されません。判断と計測は [docs/adr/0002-snapshot-attach.md](docs/adr/0002-snapshot-attach.md) にあります。
- **Snapshot で戻らない画像**: Kitty Graphics の画像のうち、PNG で送られたもの（`kitten icat` など）は、デーモンの端末が PNG を読まないので Snapshot に入らず、タブを開き直すと表示されません（RGB / RGBA で送られた画像は戻ります）。
- **デーモンのメモリ**: Snapshot のために、デーモンは各タブの端末に `scrollback_lines`（既定 10,000 行）のスクロールバックを持ちます。30 タブで約 325 MB 増えます（[docs/performance.md](docs/performance.md)）。出力が 30 秒止まったタブの端末は圧縮しますが、今の libghostty-vt（1.0.0）と macOS では、プロセスのメモリは下がりません。
- **設定の反映のタイミング**: デーモンは `config.json` を起動時にだけ読み込みます。ファイルを直接編集するときは、先に `pkill -f 'tabghostty-daemon serve'` でデーモンを止めてから編集し、Tabghostty を起動し直してください（稼働中に編集しても反映されず、設定画面からの変更時にメモリ上の値で上書きされます）。起動シェルの変更は、新しく開くタブから使われます。
- **ブラウザアクセス**: `tabghostty-daemon` はネイティブアプリ専用のため、`http://127.0.0.1:8643/` へブラウザからアクセスした場合はネイティブアプリ利用の案内ページのみを返します。
- **配布**: ローカルでビルドし、ad-hoc で署名して使う前提です。署名済みの配布物はありません。
- **シェル統合が無いタブの申告**: シェル統合が効いていないタブ（`◌`）では、プロンプトとコマンドの印が届かないので、申告の `working` / `blocked` はプロンプトに戻っても消えず、`done` / `error` も次のコマンドで消えません。プログラムが `state=clear` を送るか（Claude Code は `/exit` で送ります）、`ESC c`（RIS）で画面をリセットするか、シェルが終わると消えます。
- **申告が古いまま残ったとき**: 申告がある間は画面の判定を使わないので、プログラムが申告を更新しないまま止まると、古い状態が出続けます。プロンプトに戻る・次のコマンドを始める・`ESC c` で戻ります。

## 開発

### セットアップとテスト

```bash
make deps         # libghostty-vt と Symbols Nerd Font Mono を取得・検証して Vendor/ に置く
make build        # 全ターゲットをビルドする
make test         # Swift 側のテストを実行する（Swift Testing）
make daemon-test  # Go デーモンのテスト（純 Go と -race -tags ghostty）を実行する
```

- `make deps` は、`scripts/libghostty.lock` と `scripts/nerd-font.lock` に記録したバージョンと SHA-256 で検証します。libghostty-vt は minisign 署名も検証します。
- `make build` / `make test` を `make deps` より前に実行すると、「先に `make deps` を実行してください」と表示して止まります。
- `Vendor/` に配置される XCFramework、フォント、ライセンス、検証スタンプは git 管理外です。
- `make test-tsan` で、Thread Sanitizer 付きでテストを実行できます（端末への並行アクセスの検査）。

### アプリを作る（`make app` / `make install`）

```bash
make app                                              # daemon/ をビルドして同梱し、build/Tabghostty.app を作る
TABGHOSTTY_DAEMON=/path/to/tabghostty-daemon make app # ビルド済みのデーモンを同梱する（daemon/ はビルドしない）
open build/Tabghostty.app

make install                                          # make app のあと、/Applications/Tabghostty.app に置き換える
TABGHOSTTY_INSTALL_DIR=~/Applications make install    # 置き換える先を変える
```

- `build/Tabghostty.app/Contents/MacOS/tabghostty-daemon` に、`daemon/` のデーモンを同梱します。起動したときにデーモンが動いていなければ、これを `tabghostty-daemon serve` として起動します（アプリを終了してもデーモンは残ります）。ログは `~/Library/Logs/Tabghostty/daemon.stdio.log` に追記されます。
- デーモンの取得元は、次の順に決まります。
  - `TABGHOSTTY_DAEMON`: ビルド済みのデーモンのパス。指定すると `daemon/` はビルドしません。
  - 指定が無ければ、`make daemon` で `daemon/` を `ghostty` タグでビルドします（libghostty-vt を静的にリンクします）。ローカルに webtabinal や Node.js は不要です。
- 同梱したデーモンの出どころは、`Info.plist` の `TabghosttyDaemonRevision` に記録され、About パネルに出ます（`tabghostty-<コミット>`。`daemon/` に未コミットの変更があれば `-dirty`。ビルド済みのデーモンを使ったときは `prebuilt`）。
- アプリアイコンは、`Resources/icon.svg` から `scripts/generate-icon.swift` で作ります（`Contents/Resources/AppIcon.icns`）。アイコンを変えるときは、この SVG を差し替えます。
- `Contents/Resources/` に Symbols Nerd Font Mono と MIT ライセンスを同梱します。設定したフォントにない Nerd Font アイコンを、macOS にフォントを登録せずに表示できます。
- `make install` は、起動中の Tabghostty（`build/` から起動したものも含む）を終了してから置き換えます。デーモンには触れません。
- バンドル ID は `com.tabghostty.app` で、WebTabinal.app（`com.webtabinal.app`）とは別のアプリとして同時に動かせます。
- 署名は ad-hoc です。
- macOS の通知は `.app` として起動したときだけ出ます（`UNUserNotificationCenter` の制約）。`swift run` では通知は無効になり、設定画面の「通知」には「この環境ではシステム通知を利用できません」と出ます（未読ドットと Dock のバッジは付きます）。通知の動作は `make app` で作った `.app` で確かめてください。

### `swift run` で動かす

`.app` にしないで動かすときは、デーモンの場所を `TABGHOSTTY_DAEMON_PATH` で指定します（デーモンがすでに動いていれば不要です）。

```bash
make daemon
TABGHOSTTY_DAEMON_PATH=daemon/bin/tabghostty-daemon swift run Tabghostty
```

### 環境変数

| 変数 | 値 | 内容 |
|---|---|---|
| `TABGHOSTTY_RENDERER` | `metal`（既定）/ `coretext` | 端末の描画の実装。Metal のシェーダーは起動時にコンパイルし（Xcode は不要）、終わるまでとコンパイルに失敗したときは Core Text で描きます。比較やデバッグには `coretext` を使います |
| `TABGHOSTTY_NERD_FONT` | TTF のパス | 開発用のシンボルフォント。`.app` の同梱フォントがないときに、`Vendor/` より先に探します |
| `TABGHOSTTY_LATENCY_LOG` | `1` | キーを押してから、そのエコーを画面に出すまでの時間をログに出します（50 回ごとに中央値・95 パーセンタイル・最大）。手順は [docs/performance.md](docs/performance.md) |
| `TABGHOSTTY_DAEMON_PATH` | パス | `swift run` のときに起動するデーモン |
| `TABGHOSTTY_INSTALL_DIR` | ディレクトリ | `make install` で置き換える先（既定は `/Applications`） |
| `TABGHOSTTY_DAEMON` | パス | `make app` で同梱するビルド済みのデーモン |
| `FIXTURES_SOURCE_DIR` | パス | `make fixtures` の取り込み元（既定は `daemon/`） |

描画のログは `log stream --predicate 'subsystem == "Tabghostty"'` で見られます（category は `render` と `latency`）。

### フィクスチャ（`make fixtures`）

`Tests/Fixtures/agents/` は、`daemon/tests/fixtures/agents`（もとは webtabinal）のコピーです（エージェントの出力を記録したストリーム）。テストはコミット済みのコピーを使うので、テストの実行に webtabinal は要りません。

各フィクスチャの `screen.txt` は、同梱のデーモンの画面モデル（libghostty-vt）が作った最終画面です。`EngineParityTests` は、Tabghostty のエンジンが同じ画面を作ることを確かめます（`screen.txt` の無いフィクスチャは skip します）。

```bash
make screens                                      # daemon/ で screen.txt を作り直し、取り込む
make fixtures                                     # daemon/ から取り込み直す
FIXTURES_SOURCE_DIR=~/src/webtabinal make fixtures  # ほかのチェックアウトから取り込む
```

コピー元のリビジョンと `screen.txt` の件数は `Tests/Fixtures/SOURCE` に記録されます。

### 同梱するデーモン（`daemon/`）

```bash
make daemon        # daemon/bin/tabghostty-daemon を ghostty タグでビルドする
make daemon-test   # 既定のビルド（純 Go）と、ghostty タグ（-race 付き）でテストする
```

- cgo には、pkg-config の代わりに `daemon/scripts/pkg-config` で `Vendor/GhosttyVt.xcframework` を渡します（pkg-config も Zig も要りません。先に `make deps`）。
- webtabinal 本体の修正を取り込む手順は [daemon/UPSTREAM.md](daemon/UPSTREAM.md) にあります。

### libghostty-vt のバージョンを上げるとき

1. `scripts/libghostty.lock` の `LIBGHOSTTY_VERSION` を変え、`LIBGHOSTTY_SHA256` を空にする。
2. `bash scripts/fetch-libghostty.sh --pin` を実行する。署名を検証した `SHA256SUMS` から、SHA-256 が lock に書き込まれます。
3. `make deps && make test` を実行し、`Sources/TerminalCore/README.md` の C API 対応表を新しいヘッダに合わせて見直す。
4. 同梱のデーモンも同じ XCFramework にリンクするので、`make daemon-test` と `make screens` を実行する（`screen.txt` に記録したバージョンが変わる）。そのあと `make test` で一致検証を通す。

### C API

libghostty-vt の C 関数・型と、SPEC.md §3 の概念との対応は [Sources/TerminalCore/README.md](Sources/TerminalCore/README.md) にまとめています。実装では、この表にある名前だけを使います。
