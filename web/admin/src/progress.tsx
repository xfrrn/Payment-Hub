import { date, Heading, Panel, ResourceTable } from './common';

interface Progress {
  application: string;
  short_name: string;
  state: string;
  updated_at: string;
}
const states: Record<string, string> = {
  NEW: '待提交',
  EDITTING: '待修改',
  AUDITING: '审核中',
  REJECTED: '已驳回',
  TO_BE_CONFIRMED: '待确认',
  TO_BE_SIGNED: '待签约',
  SIGNING: '签约中',
  FINISHED: '已完成',
  CANCELED: '已取消',
  INVALID: '已失效',
  SUBMITTING: '提交中',
};
export function OnboardingProgress() {
  return (
    <>
      <Heading
        title="进件与签约"
        description="商家在业务后台提交资料并签约。这里显示最近一次同步的进度。"
      />
      <Panel title="商家进件记录">
        <ResourceTable<Progress> path="/admin/onboardings" empty="暂无商家进件记录">
          {(items) => (
            <div className="table-scroll">
              <table>
                <thead>
                  <tr>
                    <th>商家简称</th>
                    <th>业务应用</th>
                    <th>进件状态</th>
                    <th>最近更新</th>
                  </tr>
                </thead>
                <tbody>
                  {items.map((item, index) => (
                    <tr key={index}>
                      <td>{item.short_name}</td>
                      <td>{item.application}</td>
                      <td>{states[item.state] || item.state}</td>
                      <td>{date(item.updated_at)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </ResourceTable>
      </Panel>
    </>
  );
}
