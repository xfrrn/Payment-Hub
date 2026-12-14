import { date, Heading, Panel, ResourceTable } from './common';

interface Progress {
  attention?: string;
  application: string;
  short_name: string;
  state: string;
  updated_at: string;
}
const states: Record<string, string> = {
  SUBMITTED: '已送审',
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
const actions: Record<string, string> = {
  TO_BE_CONFIRMED: '请商户管理员按微信提示验证账户',
  TO_BE_SIGNED: '请将商城确认入口交给店主签约',
  REJECTED: '在商城核对驳回原因并补正',
  EDITTING: '在商城修改资料后重新提交',
  INVALID: '请核实资料和原申请状态',
  CANCELED: '请核实是否需要重新申请',
  FINISHED: '在商城核对收款及交易验收状态',
};
export function OnboardingProgress() {
  return (
    <>
      <Heading
        title="进件与签约"
        description="总部可在商城代办。店主确认服务费，商户管理员按微信要求签约。此处提示下一步，完整核验结果见商家接入。"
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
                    <th>待办提示</th>
                    <th>进件更新时间</th>
                  </tr>
                </thead>
                <tbody>
                  {items.map((item, index) => (
                    <tr key={index}>
                      <td>{item.short_name}</td>
                      <td>{item.application}</td>
                      <td>{states[item.state] || item.state}</td>
                      <td>{item.attention || actions[item.state] || '等待微信更新'}</td>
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
