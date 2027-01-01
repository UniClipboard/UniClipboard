import { ReportPreview, ReportRow, ReportSession } from './Engine';
import { runtime } from './Provider';
import { blue, bytes, card, Explanation, ink, Primary, red, SectionTitle, soft, subtle } from './Components';

const messages: Record<string, string> = {
  'empty': '过去 24 小时内没有可分享的日志。',
  'expiredPreview': '预览已过期，请重新创建报告。',
  'storage': '无法读写本机的报告记录，请检查存储空间。',
  'denied': '无法访问这份报告。',
  'limited': '操作过于频繁，请稍后再试。',
  'missing': '报告不存在或已过期。',
  'rejected': '服务器未接受这份报告。',
  'unavailable': '暂时无法处理报告，请稍后再试。'
};

function title(row: ReportRow): string {
  if (row.deleting) return '等待确认删除';
  return row.report_id || '等待确认上传';
}

@Component
export struct SupportReports {
  @Prop @Watch('dismiss') active: boolean;
  @Prop granted: boolean;
  @StorageProp('foreground') @Watch('dismiss') foreground: boolean = false;
  @State private rows: ReportRow[] = [];
  @State private selected: number = -1;
  @State private preview: ReportPreview | null = null;
  @State private operation: string = '';
  @State private notice: string = '';
  @State private deleting: boolean = false;
  @State private demo: boolean = false;
  private session: ReportSession | null = null;
  private closed: boolean = false;

  aboutToAppear(): void { this.run('history'); }
  aboutToDisappear(): void { this.dismiss(); }

  private current(): boolean {
    return !this.closed && this.active && this.foreground;
  }

  private dismiss(): void {
    this.closed = true;
    this.session?.close().catch(() => {});
    this.session = null;
  }

  private select(index: number): void {
    this.selected = index;
    this.preview = null;
    this.notice = '';
    this.deleting = false;
  }

  private async run(action: string): Promise<void> {
    if (!this.current() || this.operation) return;
    this.operation = action;
    this.notice = '';
    this.deleting = false;
    try {
      if (!this.session) {
        const opened = await runtime.openReports(() => this.current());
        if (!this.current()) {
          await opened?.close();
          return;
        }
        if (!opened) {
          this.demo = true;
          this.notice = '演示模式不会上传诊断报告。';
          return;
        }
        this.session = opened;
      }
      const session = this.session;
      if (action === 'copy') {
        const row = this.rows[this.selected];
        if (!row.report_id || row.deleting || row.expires_at_ms <= Date.now()) {
          this.notice = messages.missing;
          return;
        }
        await runtime.copyDraft(row.report_id, () => this.current() && row.expires_at_ms > Date.now(), this.granted);
        if (this.current()) this.notice = this.granted ? '已复制报告编号。' : '已写入剪贴板，未核验内容。';
        return;
      }
      if (action !== 'prepare') {
        const result = await session.update(action, this.selected);
        if (!this.current()) return;
        this.rows = result.records;
        this.select(result.index);
        if (result.problem) {
          if (result.problem !== 'unconfirmed') this.notice = messages[result.problem] ?? messages.unavailable;
          return;
        }
        if (action === 'delete') this.notice = '已删除报告。';
        if (action !== 'history' || this.rows.length) return;
      }
      const preview = await session.prepare();
      if (!this.current()) return;
      if (preview.problem) this.notice = messages[preview.problem] ?? messages.unavailable;
      else this.preview = preview;
    } catch {
      if (!this.current()) return;
      if (action === 'copy') {
        this.notice = '无法确认复制结果，请重试。';
      } else {
        // A failed bridge reply may follow a committed owner operation.
        this.session?.close().catch(() => {});
        this.session = null;
        this.select(-1);
        this.rows = [];
        this.notice = '无法确认操作结果，请重新加载报告记录。';
      }
    } finally {
      if (this.current()) this.operation = '';
    }
  }

  @Builder
  private secondary(label: string, action: () => void, destructive: boolean = false) {
    Button(label).height(48).width('100%').fontSize(16).backgroundColor(soft)
      .fontColor(destructive ? red : blue).enabled(!this.operation).onClick(action)
  }

  @Builder
  private history() {
    Primary(this.session ? '新建报告' : '重新加载', () => this.run(this.session ? 'prepare' : 'history'), !this.operation)
    if (this.rows.length) {
      SectionTitle('本机报告记录')
      ForEach(this.rows, (row: ReportRow, index: number) => {
        Column({ space: 5 }) {
          Text(title(row)).fontSize(16).fontColor(ink)
          Text(new Date(row.created_at_ms).toLocaleString('zh-CN', { hour12: false })).fontSize(13).fontColor(subtle)
        }.width('100%').padding(16).alignItems(HorizontalAlign.Start).backgroundColor(card).borderRadius(16)
          .enabled(!this.operation).accessibilityRole(AccessibilityRoleType.BUTTON).onClick(() => this.select(index))
      }, (row: ReportRow, index: number) => index + ':' + row.created_at_ms + ':' + title(row))
    }
  }

  @Builder
  private review(summary: ReportPreview) {
    Column({ space: 12 }) {
      Text('接收方：Unic 支持团队').fontSize(18).fontWeight(FontWeight.Medium).fontColor(ink)
      Text('过去 24 小时 · ' + summary.count + ' 条日志 · ' + bytes(summary.size)).fontSize(15).fontColor(blue)
        .id('support-report-summary')
      Text('只上传筛选后的运行日志，可能包含调试记录。不包含剪贴板正文、设备地址、配对码或凭据。')
        .fontSize(15).lineHeight(22).fontColor(ink)
      Text('支持团队及其诊断助手可凭编号查看报告。报告保留 7 天，你可以提前删除。')
        .fontSize(15).lineHeight(22).fontColor(ink)
      if (summary.partial) {
        Text('部分日志不可用，报告仅包含可读取的记录。').fontSize(14).fontColor(subtle)
      }
    }.padding(18).width('100%').alignItems(HorizontalAlign.Start).backgroundColor(card).borderRadius(20)
    Primary(this.operation === 'upload' ? '正在上传…' : '确认上传', () => this.run('upload'), !this.operation)
    if (this.rows.length) { this.secondary('查看报告记录', () => this.select(-1)) }
  }

  @Builder
  private receipt(row: ReportRow) {
    if (row.deleting) {
      Explanation('尚未确认删除结果。请再次删除以确认。')
      this.secondary('再次删除', () => this.run('delete'), true)
    } else if (this.deleting) {
      Explanation('删除后支持团队将无法再查看这份报告。已查看的内容无法撤回。')
      this.secondary('确认删除', () => this.run('delete'), true)
      this.secondary('取消', () => { this.deleting = false; })
    } else {
      if (row.report_id) {
        Column({ space: 12 }) {
          Text('报告编号').fontSize(15).fontColor(subtle)
          Text(row.report_id).fontWeight(FontWeight.Medium).fontSize(20).fontColor(ink).id('support-report-id')
          Text('请将编号发给支持团队，以便排查问题。').fontSize(15).fontColor(ink)
          Text('到期时间：' + new Date(row.expires_at_ms).toLocaleString('zh-CN', { hour12: false })).fontSize(14).fontColor(subtle)
        }.width('100%').padding(18).backgroundColor(card).borderRadius(20)
        Primary('复制报告编号', () => this.run('copy'), !this.operation)
      } else {
        Explanation('尚未确认上传结果。请先查询状态，避免重复提交。')
        Primary('查询状态', () => this.run('check'), !this.operation)
        if (row.can_retry) { this.secondary('重试上传', () => this.run('retry')) }
      }
      this.secondary('删除报告', () => { this.deleting = true; this.notice = ''; }, true)
    }
    this.secondary('返回报告记录', () => this.select(-1))
  }

  build() {
    Column({ space: 12 }) {
      if (this.preview) { this.review(this.preview) }
      else if (this.selected >= 0) { this.receipt(this.rows[this.selected]) }
      else if (!this.demo) { this.history() }
      if (this.operation) { LoadingProgress().width(24).height(24).color(subtle) }
      if (this.notice) { Explanation(this.notice) }
    }.width('100%')
  }
}
