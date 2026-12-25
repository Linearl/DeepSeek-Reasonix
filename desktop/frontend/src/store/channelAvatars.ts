// tl2463: 群聊发送者头像的展示偏好 store（collabDisplay/task705 同模式）。
//
// 为什么走 store 而不是 prop 链：开关在群详情抽屉（ChannelDetailDrawer）、
// 消费在消息流（ChannelMessageStream），两组件分属两处装配（内嵌视图/tab
// 工作区），zustand 单源订阅让抽屉翻转即时驱动流重渲染，宿主面板零接线
// （不改 ChannelChatPanel/ChannelWorkspacePanel 的 prop 面）。持久化经
// lib/channelAvatars（localStorage），store 只缓存已落盘值。
// 默认关（铁律 2 / A1）：readSenderAvatarsEnabled 缺省 false，未开启时
// 消息流渲染与该 store 存在之前逐字节同价。

import { create } from "zustand";
import {
  addCustomAvatarToLibrary as persistCustomAvatarToLibrary,
  readChannelAvatars,
  readCustomAvatarLibrary,
  readSenderAvatarsEnabled,
  writeChannelAvatar,
  writeSenderAvatarsEnabled,
  type ChannelAvatarMap,
} from "../lib/channelAvatars";

type ChannelAvatarState = {
  /** tl2463 R3：发送者头像开关（全局一个，R5；缺省 false）。 */
  enabled: boolean;
  /** contactId → 规一化 dataURL（预设 SVG 或自定义 PNG；human 键=HUMAN_LOCAL 值）。 */
  avatars: ChannelAvatarMap;
  /** tl2480：自定义头像库（选择弹窗网格随内置预设同列展示，跨重开可复用）。 */
  library: string[];
};

export const useChannelAvatarsStore = create<ChannelAvatarState>(() => ({
  enabled: readSenderAvatarsEnabled(),
  avatars: readChannelAvatars(),
  library: readCustomAvatarLibrary(),
}));

/** 翻转开关：localStorage 先落盘（失败不阻塞内存态，同 collabChatMemory 口径），再同步 store。 */
export const setSenderAvatarsEnabled = (enabled: boolean): void => {
  writeSenderAvatarsEnabled(enabled);
  useChannelAvatarsStore.setState((current) => (current.enabled === enabled ? current : { enabled }));
};

/**
 * 写/删一条自定义头像（dataUrl=null=删除）。返回 false=校验或存储失败
 * （配额满/非法 URL）——调用方据此走 avatarSetFailed 如实报错，不静默；
 * 返回 true=localStorage 已落盘且 store 已同步（A3 读回同值）。
 */
export const setChannelAvatar = (contactId: string, dataUrl: string | null): boolean => {
  const stored = writeChannelAvatar(contactId, dataUrl);
  if (!stored) return false;
  useChannelAvatarsStore.setState((current) => {
    if (dataUrl === null) {
      if (!(contactId in current.avatars)) return current;
      const avatars = { ...current.avatars };
      delete avatars[contactId];
      return { avatars };
    }
    if (current.avatars[contactId] === dataUrl) return current;
    return { avatars: { ...current.avatars, [contactId]: dataUrl } };
  });
  return true;
};

/**
 * tl2480：自定义头像入库（localStorage 先落盘，再同步 store 的单源真相）。
 * 返回 false=非法/库满/存储失败——调用方走头像设置失败提示，不静默。
 */
export const addCustomAvatarToLibrary = (dataUrl: string): boolean => {
  const stored = persistCustomAvatarToLibrary(dataUrl);
  if (!stored) return false;
  useChannelAvatarsStore.setState({ library: readCustomAvatarLibrary() });
  return true;
};
