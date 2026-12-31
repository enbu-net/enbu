"""Fail closed when a named release scenario is skipped, renamed or missing."""

import sys
from pathlib import Path

from run_checks import APP, CORE, MERGE, STORE, named, run

CASES = [
    (CORE, "一括送信の途中で共有相手が変わったら次の送信を止める", "BatchKeepsReviewedAudience"),
    (CORE, "管理変更の途中で端末の処理が止まっても未公開の記録だけを回収する", "AuthorityPowerLoss"),
    (CORE, "オフライン中に管理者が交代しても取り消し依頼を届ける", "OfflineCancellationAfterHandover"),
    (CORE, "中断した権限変更は一覧の取得や再起動で公開しない", "InterruptedRoleChange"),
    (CORE, "最終送信の一時停止を自動で再送しない", "PauseAtPublication"),
    (CORE, "明示的な再送中でも再度停止できる", "StopDuringManualRetry"),
    (APP, "デスクトップの中断を送信と権限変更の両方で検証する", "DesktopPauseAndRoleStop"),
    (CORE, "正当な別端末の確定と管理交代が重なっても再接続できる", "AuditMemberTakeoverOverlap"),
    (CORE, "同じ管理端末の矛盾した管理履歴を採用しない", "ConcurrentControlsFromSameDeviceStayBlocked"),
    (CORE, "断片欠落時も確認済みの保留範囲だけで復旧する", "RecoveryMissingPartReview"),
    (CORE, "権限変更が部分的に失敗した後で未公開データを回収する", "InterruptedAuthorityStage"),
    (CORE, "重複削除の後も共通の版に戻せる", "TwoDeletes"),
    (CORE, "削除と同時に届いた編集を残す", "DeletePlusEdit"),
    (CORE, "繰り返し行の対応が曖昧なときに誤った案を出さない", "AmbiguousPositions"),
    (CORE, "容量を使い切った管理者も読み取りと整理ができる", "QuotaAllowsOwnerReadsAndCleanup"),
    (CORE, "容量不足で止まった初期化は明示的に再開する", "ExplicitInitAfterQuota"),
    (CORE, "管理を交代しても取り消した断片を回収する", "CancelBeforeRecoveryDesignation"),
    (CORE, "無効な回収依頼が復旧端末の登録を妨げない", "InvalidTicketCannotBlockRecovery"),
    (CORE, "管理権限の変更は巨大な資料を転送する前に確認する", "LargeAuthorityReview"),
    (CORE, "低速な保存先でも確認待ちを保留できる", "RecoverySlowBodyReview"),
    (APP, "編集権限の解除に必要な確認を RPC で返す", "RPCDowngradeReview"),
    (CORE, "復旧後、別環境に残った処理を初回巡回前に警告する", "RecoveryWarnsBeforeFirstMaintenance"),
    (CORE, "古い送信記録だけでは本文を復元できないと区別する", "DraftBodyAfterReceiptExpiry"),
    (CORE, "統合後に同じ手元のファイルを再編集できる", "RepeatedEdit"),
    (APP, "別名で保存したコピーの更新先を維持する", "SaveAsFollowup"),
    (APP, "両方を残した後の送信先を元のパスから確認できる", "KeepBothNative"),
    (CORE, "復元期間後の同じ名前の再作成は明示的に確認する", "ReuseAfterUndoExpiry"),
    (CORE, "保存履歴の64枠すべてを使える", "SavedCopies64"),
    (CORE, "同時に発行した複数の招待に同一端末から参加できる", "TwoInvitationsOnUsedDevice"),
    (CORE, "環境をまたぐ共有解除の対象と承認を照合する", "RemoveDeviceAcrossEnvironments"),
    (APP, "端末の一括解除を画面から実行できる", "NativeDeviceRemoval"),
    (CORE, "環境の利用停止と再開を権限・閲覧と組み合わせる", "ArchiveRetainsAccess"),
    (CORE, "名前変更で元の版と新しい名前を同時に更新する", "AtomicMove"),
    (CORE, "受信の再開時も検証し、未受信の断片だけを取り直す", "ResumeAuthenticatedDownload"),
    (APP, "フォルダーの確認にないファイルと既存名を送らない", "FolderTickets"),
    (APP, "複数選択の確認後に差し替えた原本を拒否する", "MultiSelectionGuards"),
    (APP, "複数の環境で同名でも別々の内容を保存する", "CombinedExport"),
    (APP, "接続確認は書き込まず、入力の不足を区別する", "StorageProbe"),
    (APP, "保存先を変えても鍵と履歴の確認を引き継ぐ", "SwitchPreservesJournalAndPin"),
    (APP, "切り替え中の強制終了でも別の端末記録と混同しない", "SwitchReservationAndCollision"),
    (APP, "保存先の全内容と確認待ちの変更を照合する", "SwitchChecksEveryObjectAndInbox"),
    (APP, "画面を開かずに自動処理を実行し、管理者以外は拒否する", "HeadlessOwnerMaintenance"),
    (APP, "管理端末が閉じている間の変更も一般参加者が一覧で検出する", "UnsealedChangesReachOpenWindow"),
    (CORE, "招待時点を照合できた場合に限り、申請作成前の日常更新も許容する", "InviteThroughOrdinaryUpdates"),
    (CORE, "表示する環境の変更のないページだけ再利用する", "ListingReusesOnlyVisibleScope"),
    (CORE, "表示用の索引があっても保存先で消えたデータを確定しない", "ListingCannotCertifyUnavailableLeaves"),
    (CORE, "権限が変われば以前の表示用データを再利用しない", "ListingAccessChange"),
    (CORE, "一覧の再表示だけで未確認の下書きを消さない", "ListingDoesNotReleaseDraft"),
    (CORE, "索引の一時保存は容量とページ数の両方を制限する", "ListingCacheLimit"),
    (CORE, "再利用する索引も識別子と所属を照合する", "ListingChecksDigestAndAssociatedData"),
    (CORE, "同時編集と削除でも別ファイルを含む変更が一部だけ反映されない", "ConcurrentEditDeleteAndAtomicResolution"),
    (CORE, "依存関係を含む5件の全120通りの配達順で生き残る版が同じ", "RegisterAllDeliveryOrders"),
    (CORE, "分岐と削除が混じった履歴でも観測されていない変更が消えない", "PropertyDeliveryDAG"),
    (CORE, "別々の行は両方を保持し、同じ行の異なる変更は保留する", "PropertySiblingLines"),
    (CORE, "同じ行が繰り返されても左右の交換で結果が変わらない", "PropertyMergeSymmetric"),
    (CORE, "履歴整理後も元の版を照合し、統合後に旧データを回収する", "MergeAfterCutAndPrune"),
    (CORE, "確認後に3件目が到着したら古い統合案を拒否する", "ReviewedMergeAndLateThird"),
    (CORE, "バイナリや重複箇所を推測で統合せず、両方を別名で保持できる", "ManualConflictNoGuess"),
    (CORE, "削除の取り消しは同じ共有範囲に限定し、期限後は回収する", "RecycleAndAudienceBoundary"),
    (CORE, "送信応答を失った最後の断片まで取り消す", "CancellationIncludesUnconfirmedWrite"),
    (CORE, "削除応答の消失後に再起動しても同名の新しいファイルは消さない", "DeleteRetryAfterLostReply"),
    (CORE, "応答消失後に短くなった原本で再開しても末尾を切り捨てない", "ShorterRetryWithLostAck"),
    (CORE, "転送中の履歴整理は許容し、共有先や元の版の変更は止める", "StreamingThroughOrdinaryCut"),
    (CORE, "通信打ち切りを正しいファイル終端と混同しない", "ShortStreamIsNotEOF"),
    (CORE, "空ファイルは保持し、改変された断片は拒否する", "StreamEmptyAndCorruption"),
    (CORE, "64ビットの長さで最後の断片と範囲外を区別する", "PropertyByteExactPartRange"),
    (CORE, "取り消し、容量不足、応答消失、再起動を混ぜても内容と断片数が一致する", "DSTDeliveryQuotaCrashAndRecovery"),
    (CORE, "再暗号化を1断片ずつ進め、途中の履歴整理後も読み直しを抑える", "BoundedRekeySurvivesCuts"),
    (CORE, "2人目の権限剥奪で対象を再評価し、両者のアクセスを止める", "TwoRemovalsRestartAndLargeMaterial"),
    (CORE, "管理者と最初の復旧担当を失っても別の指定端末で全環境を引き継ぐ", "LossOfOwnerAndFirstRecovery"),
    (CORE, "新しい招待に対して過去の保存状態を提示した場合は信頼情報を書かない", "FreshInviteAgainstOlderStore"),
    (CORE, "64通りの休止位置から圧縮後の管理履歴へ追従できる", "AllSleepPositions"),
    (CORE, "管理を引き継いだ境界を飛ばさずに再開する", "CompactionAcrossSleepAndHandover"),
    (CORE, "未送信の下書きや旧権限の変更を自動送信しない", "MaintenanceNeverSendsStagedOrOldEdits"),
    (CORE, "権限剥奪後の再参加でも古い下書きは明示確認を待つ", "LateDraftAndRemoval"),
    (CORE, "欠損した本文を緊急解除で確定済みにしない", "EmergencyRemovalCannotCertifyMissingContents"),
    (CORE, "共有先の確認後に権限が変わったら送信を拒否する", "MembershipCannotChangeUnderFileConfirmation"),
    (APP, ".env も重複行、改行、任意のバイトを含めて元のまま保存できる", "OpaqueDotenvFile"),
    (APP, "廃止した操作と入力項目をCLI・RPCで拒否する", "RemovedActionsRejected"),
    (CORE, "同名ファイルを環境ごとに独立して保存し、片方の権限を外しても他方の内容は変わらない", "SameNameInSeparateEnvironments"),
    (CORE, "索引を分割し、1件だけの更新は該当ページだけ書き換える", "PartitionedIndex"),
    (APP, "保存先の競合で既存ファイルを上書きせず、未検証の平文を公開しない", "NoPartialOrOverwrite"),
    (APP, "選択後に変更された原本と使い回しの操作票を拒否する", "NativePickerAndSingleUseTickets"),
    (APP, "未同期終了の警告、明示的なプレビュー、古い承認の拒否を確認する", "NativeWarningAndReviewBindings"),
    (CORE, "少量の変更も管理コマンドなしで確定し、作成者に受領を返す", "IdleMaintenanceWithoutManualCut"),
    (CORE, "新規端末で確認済みの署名と招待を照合し、初回取得回数を抑える", "TrustedInviteStartsAtSignedTip"),
    (CORE, "900 GiB 地点の取り消しで応答未確認分を含む全範囲を処理する", "Sweep900GiBRange"),
    (STORE, "S3互換サーバーで条件付き作成、履歴整理、再読み込みを確認する", "S3"),
    (STORE, "GHCR互換サーバーでも保存と再読み込みを確認する", "GHCR"),
    (CORE, "同じファイルの更新だけで一覧上限を超えても、個別と一覧で同じ版が見え、整理後も別端末で読める", "HotRouteBeyondListLimit"),
    (CORE, "分割した一覧がすべて空なら履歴を確定せず、復帰後は複数ファイルの一括更新を全件保持する", "IncompleteSplitBlocksCheckpoint"),
    (CORE, "形式モデルの全9入力を左右両順で実際の行統合と照合する", "ReconcileFiniteDomain"),
    (CORE, "1 TiB超の確定済み管理情報を2回の計画解除と開始時に本文転送なしで処理する", "PlannedTerabyteDescriptor"),
    (CORE, "他の端末から更新済みのファイルは二度書き換えない", "PlannedReplacementSupersedesWork"),
    (CORE, "通常解除の再暗号化を中断せず、後の計画解除と区別する", "StrictThenPlannedDuringRewrite"),
    (CORE, "計画解除の後に削除した本文は復元期間中も追跡し、更新開始時に回収する", "PlannedHistoryAtDeadline"),
    (CORE, "容量不足・応答消失・時計逆行・半年の離脱・緊急解除・復旧解除でも更新を完了する", "DSTPlannedRotation"),
    (CORE, "有限の管理情報が複数の更新期限を持つ参照モデルと一致する", "PropertyRotationObligations"),
    (CORE, "世代の不整合を拒否し、合計が64ビットを超えてもサイズを保持する", "RotationLimits"),
    (CORE, "閲覧者が変わらない権限変更では鍵と索引を維持し、書き込みの可否だけが変わる", "RightsOnlyKeepsPagesAndWraps"),
    (CORE, "新しい断片への余分な照会を省き、保存後の照合と再開時の確認は残す", "FreshPartRequests"),
    (CORE, "鍵更新の作業リストを1回の処理枠の2倍以内に抑え、全件を古い順に並べた場合と同じ版を選ぶ", "RotationSelectionBound"),
    (APP, "権限を見直した後、再参加した端末に以前の確認を使えない", "RoleRequiresCurrentReview"),
    (APP, "画面から手動の保守や保護の延期を実行できない", "DesktopAutomaticProtection"),
    (APP, "共有をやめるとすぐにアクセスが外れ、自動処理で既存ファイルの保護が完了する", "NativeStopSharingStartsProtection"),
    (APP, "計画解除に保存先のアクセス停止と最新の状態と明示確認が必要", "OffboardConfirmation"),
    (CORE, "4端末で3件目の前後、容量不足、応答消失、権限の再付与を組み合わせ、整理と再起動後も全端末の版が一致する", "DSTReviewedMergeSchedules"),
    (CORE, "端末に保存したコピーを再起動後に照合し、確認中の変更・再付与・作り直し・期限切れを検出する", "DSTOfflineCopy"),
    (CORE, "同じ行の変更・バイナリ・上限超過・元の版が不明な場合に統合しない", "OfflineAlternatives"),
    (CORE, "公開する入力・共有先・出力のいずれかが変わると同じ承認を使えない", "PropertyOfflineReview"),
    (APP, "デスクトップで古いコピーの上書きを拒否し、確認した統合案だけ一度反映する", "OfflineNativeTicket"),
    (CORE, "65件の削除を再起動後も復元可能にし、期限を過ぎた履歴は回収する", "BatchUndo"),
    (CORE, "参加申請がファイル更新や他者の参加をまたぎ、権限変更で失効する", "AdmissionWhileWorking"),
    (APP, "照合コードが1件でも違う場合、まとめて承認した全端末の参加を止める", "AtomicBatchApproval"),
    (APP, "参加済みの端末が混ざった申請ではほかの端末も追加しない", "BatchRejectsExistingDevice"),
    (APP, "承認時に端末ごとの識別と権限を照合し、画面から直接のパス指定を拒否する", "NativeBatchApproval"),
    (CORE, "一度に処理する本文の件数とバイト数を制限し、1 TiB の未確認ファイルを検出する", "RemovalReviewBudget"),
    (CORE, "保留範囲を承認後に照合し、大きな未確認本文を取得せず共有を止める", "LargeInboxRemovalReview"),
    (APP, "保留する変更の件数を返し、同意していない保留を拒否する", "NativeHeldChanges"),
    (CORE, "短い起動を繰り返しても更新の少ない環境とほかの環境の保護を進める", "RestartedMaintenance"),
    (CORE, "送信の再試行に失敗しても別環境の処理を進める", "RetryIsolation"),
    (CORE, "受領の確認に失敗しても別環境の処理を進める", "ReceiptIsolation"),
    (CORE, "削除権限のない編集者の取り消しを管理者が引き継ぐ", "DelegatedCancellation"),
    (CORE, "取り消し通知の再起動・応答喪失でも同じ対象だけを消す", "DelegatedRestartAndLostReply"),
    (CORE, "公開中・復元可能な版を取り消し通知で削除しない", "DelegatedRejectsPublishedAndUndo"),
    (CORE, "別の送信を指す取り消し通知を拒否する", "DelegatedRejectsFalseTarget"),
    (CORE, "管理者交代と削除中断をまたいで回収を続ける", "DelegatedTakeoverAndInterruptedDelete"),
    (CORE, "取り消し通知の処理でほかの端末を待たせ続けない", "DelegatedFairness"),
    (CORE, "不完全な一覧や証拠不足の場合に回収を止める", "DelegatedPartialListingAndMissingEvidence"),
    (APP, "別環境だけの更新では表示中の一覧を取り直さない", "OtherScopeDoesNotReloadCatalog"),
    (APP, "共有解除後に以前の一覧と検索用の一覧を両方無効にする", "RevokedViewDropsBothCatalogs"),
    (APP, "共有を外された後でも元のファイル名を選んで下書きを保存する", "DraftPickerAfterRevocation"),
    (APP, "共有解除後も開ける環境を見つける", "AccessibleEnvironmentAfterRemoval"),
    (CORE, "復旧担当の指定後に増設した環境も含めて引き継ぐ", "RecoveryCoversEveryScope"),
    (CORE, "異なる招待や保存済みの履歴と矛盾する状態を拒否する", "DeclineWrongInviteAndChangedPin"),
    (CORE, "置換または欠落した本文を採用しない", "RefuseSubstitutedOrMissingMaterials"),
    (CORE, "書き込みの応答消失から再起動して再開する", "ResumptionAfterLossOfEveryKindOfReply"),
    (CORE, "圧縮後も確認した記録と異なる履歴を拒否する", "CompactionRejectsAnotherPin"),
    (CORE, "メンバー情報を再利用する際も現在の権限を要求する", "CachedMembershipStillRequiresCurrentAccess"),
    (CORE, "再暗号化中に再起動しても転送済みの断片を保持する", "RekeyRestartRetainsAlreadyUploadedParts"),
    (CORE, "自動処理の一時記録を確定の根拠にしない", "MaintenanceCacheIsAdvisory"),
    (CORE, "4 GiB・1 TiB・64ビット上限付近の断片と回収範囲を計算する", "TerabyteAddressing"),
    (CORE, "転送の再開と回収処理量の上限を検査する", "StreamResumeAndBoundedPrune"),
    (APP, "対話と自動処理の両方で必要な確認を要求する", "HumanAndMachineConfirmations"),
    (APP, "CLI の構造化入出力を検査する", "MachineCLI"),
    (APP, "一覧のページングと検索で古いページ指定を検出する", "PagedMetadataSearchAndStaleCursor"),
    (APP, "2端末で招待から承認まで進める", "TwoDeviceJoin"),
    (APP, "利用停止中の環境への招待を拒否する", "NoInvitationToArchivedEnvironment"),
    (APP, "招待の基準となる履歴と表現を検査する", "InviteIsPinnedAndCanonical"),
    (APP, "送信前の原本変更を検出する", "SourceChange"),
    (APP, "管理者用の常駐処理を通常の RPC から起動できない", "ServiceArguments"),
    (STORE, "OCI の保存先コピーを照合する", "VerifyOCICopy"),
    (STORE, "S3 の保存先コピーを照合する", "VerifyS3Copy"),
    (MERGE, "反復行・追加・削除・改行形式の異なる統合例を照合する", "SafeText"),
    (MERGE, "反復行292,488通りで行位置の違う案を出さない", "SafeTextRepeatedRows"),
    (MERGE, "LF と CRLF で挿入・削除・置換の34,884通りを照合する", "SafeTextDistinctEdits"),
    (MERGE, "反復行への挿入・削除・置換24,468通りを左右両順で照合する", "SafeTextMixedRepeatedEdits"),
    (CORE, "同一内容でも別の端末、版、確認時点の承認は使えない", "MergeApprovalIsSpecific"),
    (CORE, "復元中に予期せず本文が途切れても削除前の版を保持して再試行できる", "UndoRejectsTruncatedSource"),
    (CORE, "名前変更中に最初や最後の断片が途切れたら原本を保つ", "RenameRejectsTruncatedSource"),
    (APP, "複数環境の表示中も元の画面の新着通知を失わない", "OverviewPreservesNewFileNotice"),
    (APP, "フォルダー転送の途中失敗でも送信済み件数と除外件数を返す", "FolderFailureTotals"),
    (APP, "フォルダー名とファイル名の衝突を一括保存前に検出する", "CombinedExportPreflight"),
    (APP, "一括保存の途中失敗でも実際の出力先を表示する", "CombinedExportPartialFolder"),
    (APP, "権限喪失を検知した後は以前のページを再表示できない", "OverviewRevocationDropsCursor"),
    (APP, "複数環境の一覧でも1ページ分だけの詳細を返す", "OverviewPageBound"),
    (CORE, "復旧担当者が他の担当者の確認結果を使えない", "TakeoverReviewBoundToGuardian"),
    (CORE, "通常・緊急の共有解除の応答が消えても再起動後に警告する", "SingleRemovalWarningAfterLostReply"),
    (CORE, "参加・権限変更で容量不足になった場合の未公開記録を回収する", "SingleAuthorityStageCleanup"),
    (CORE, "再暗号化中の引き継ぎ後に旧管理者の作業を整理する", "RetireInterruptedRekeyAfterTakeover"),
    (CORE, "応答消失後に引き継いでも公開済みの本文を削除しない", "PublishedRekeyAfterTakeover"),
    (CORE, "別の更新で不要になった再暗号化の断片を回収する", "InterruptedRekeySupersededDuringDowngrade"),
    (CORE, "管理交代と履歴圧縮をまたぐ招待の利用条件を確認する", "AdmissionAfterCompactionAndTakeover"),
    (CORE, "複数環境の本文確認にかける時間を操作全体で制限する", "RecoverySharesVerificationDeadline"),
    (CORE, "初回送信の状態確認中に切断した場合も再送できる", "SendInterruptedRefresh"),
    (CORE, "端末が満杯になったときに記録のない下書きを残さない", "QuotaStageLeavesOnlyCommittedDrafts"),
    (CORE, "元の管理者の送信取り消しを引き継ぎ後も処理する", "FormerOwnerCancellation"),
    (CORE, "完了済みの回収依頼が再度届いても処理できる", "CancelledTicketReplayAfterCleanup"),
    (CORE, "回収依頼の途中で管理者が変わっても新しい管理者へ届ける", "CancellationConcurrentHandover"),
    (CORE, "応答消失と回収担当の交代を組み合わせる", "LostBatchCancellationHandover"),
    (CORE, "途中の受信記録が壊れたら不完全なデータを書き出さずに再取得する", "DownloadRejectsDamagedResume"),
    (CORE, "受信の再開前に権限を検証し、解除後も端末内の断片を消せる", "ResumeRequiresCurrentAccess"),
    (APP, "複数環境から同名の資料を保存した後も更新先を区別する", "CombinedExportEditKeepsOrigin"),
    (CORE, "出力先のない下書き保存を安全に拒否する", "DraftDestinationRequired"),
    (CORE, "取り消しの再処理で一覧取得に失敗した場合は回収依頼を残す", "CancelledTicketNeedsFullListing"),
    (CORE, "初回状態確認の失敗後に共有先が変わっていたら自動で再送しない", "RetryStaysBoundAfterLostRefresh"),
    (CORE, "復旧担当を登録する直前の回収依頼を取りこぼさない", "CancellationDuringGuardianPublication"),
    (CORE, "同じ名前の環境を開いても中断した転送を誤再開せず元の環境で再開する", "PausedUploadAcrossIdenticalLabels"),
    (CORE, "別々に同名ファイルを作っても整理前後で両方を残し統合を提案しない", "IndependentCreationsKeepBoth"),
    (CORE, "管理・復旧端末のない状態で編集者・閲覧者・新規端末が管理権限を取得できない", "NoImplicitTakeoverAfterTotalLoss"),
]


if sys.platform != "win32":
    CASES.append((APP, "ハードリンクを使えない保存方法でも既存ファイルを保持する", "NamedSaveFallback"))
    CASES.append((APP, "保存中に置き換えられたファイルを削除しない", "SaveDoesNotRemoveSubstitutedFile"))
    CASES.append((APP, "代替の保存中も検証用の一時データを暗号化し、途中で切れたら公開しない", "SpoolIsEncryptedAndTruncationBlocksPublication"))
    CASES.append((APP, "代替の保存処理で検証途中にプロセスが終了しても平文を残さない", "InterruptedFallbackLeavesNoPlaintext"))
if sys.platform.startswith("linux") or sys.platform == "win32":
    CASES.append((APP, "保存途中にプロセスを強制終了しても平文の一時ファイルが残らない", "InterruptedSaveLeavesNoPlaintext"))

DELIVERY = [f"accepted={a}/offline={b}" for a in ("false", "true") for b in ("false", "true")]
SCHEDULES = {
    "TestPauseAtPublication": DELIVERY,
    "TestInterruptedRoleChange": DELIVERY,
    "TestRecoveryMissingPartReview": ["disable", "takeover"],
    "TestRecoveryWarnsBeforeFirstMaintenance": ["disable-recovery", "takeover"],
    "TestMergeApprovalIsSpecific": ["reviewer", "checkpoint", "other-file-set"],
    "TestOverviewPreservesNewFileNotice": ["same", "other", "failed"],
    "TestRenameRejectsTruncatedSource": ["0", "1"],
    "TestSingleRemovalWarningAfterLostReply": ["normal", "emergency"],
    "TestSingleAuthorityStageCleanup": ["admit", "promote", "remove", "urgent", "environment"],
    "TestDSTOfflineCopy": ["restart", "changed-source", "changed-remote", "regrant", "expired", "recreated", "bad-review"],
    "TestDSTPlannedRotation": ["quota", "lost-ack", "rollback", "offline", "urgent", "recovery"],
    "TestDSTDeliveryQuotaCrashAndRecovery": ["17", "37", "73"],
    "TestDSTReviewedMergeSchedules": [
        f"{mode}/reverse={direction}"
        for mode in ("early", "late", "lost-ack", "quota", "regrant")
        for direction in ("false", "true")
    ],
}


def main():
    result = Path(".tmp/next/review.md")
    result.parent.mkdir(parents=True, exist_ok=True)
    result.write_text("# 検査実行中\n", encoding="utf-8")
    required = [(package, "Test" + suffix) for package, _, suffix in CASES]
    if len(required) != len(set(required)):
        raise SystemExit("Duplicate named scenario")
    for name, schedules in SCHEDULES.items():
        owner, = [p for p, test in required if test == name]
        required.extend((owner, f"{name}/{sub}") for sub in schedules)
    run(["-tags=fixture", "./pkg/next/...", "./cmd/enbu-next", "./pkg/merge"], required)
    properties = [suffix for package, _, suffix in CASES if package == CORE and suffix.startswith("Property")]
    named("PBT", properties, ["-tags=fixture"], ["-rapid.checks=2000", "-rapid.seed=861723"], samples=2000)
    report = ["# enbu 次期版の回帰検査", "", "| 番号 | 確認する性質 | Go テスト | 結果 |", "|---|---|---|---|"]
    for i, (package, label, suffix) in enumerate(CASES, 1):
        report.append(f"| {i} | {label} | `{package}.Test{suffix}` | 通過 |")
    report.extend(["", "## 個別に通過を要求した実行条件", ""])
    for name, checks in SCHEDULES.items():
        report.extend(f"- `{name}/{check}`" for check in checks)
    result.write_text("\n".join(report) + "\n", encoding="utf-8")
    print(f"PASS {len(CASES)} named scenarios, {len(required)-len(CASES)} subtests and {len(properties)} properties. See {result}.")


if __name__ == "__main__":
    main()
