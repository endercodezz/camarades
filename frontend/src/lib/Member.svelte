<script lang="ts">
  import type { Snippet } from "svelte";
  import type { Member } from "./api";
  import { t } from "./i18n.svelte";
  import Chat from "./Chat.svelte";
  import Profile from "./Profile.svelte";
  import Quotas from "./Quotas.svelte";
  import Icon from "./Icon.svelte";
  import Offers from "./Offers.svelte";
  import Connect from "./Connect.svelte";
  let {
    info,
    refresh,
    security,
    token,
    save,
  }: {
    info: Member;
    refresh: Snippet;
    security: Snippet;
    token: string;
    save: (path?: string, method?: string, body?: object) => Promise<boolean>;
  } = $props();
</script>

<main class="wrap layout member">
  <Profile name={info.name} subtitle={t("Team member")}>
    <div class="profile-links">
      <div><Icon name="team" size={16} />{info.team.name}</div>
      <a href="#security"><Icon name="settings" size={16} />{t("Settings")}</a>
    </div>
    <div class="profile-section">
      <b>{t("Client base URL")}</b>
      <code>{location.origin}/v1</code>
    </div>
  </Profile>
  <div class="content">
    <section class="box">
      <div class="box-title">
        <code>Camarades / <b>{t("Overview")}</b></code>{@render refresh()}
      </div>
      <div class="prose">
        {t("Gateway requests today. Shared limits reset at 00:00 UTC.")}
      </div>
    </section>
    <div class="stats">
      {#each [[info.team.used, t("requests today")], [info.team.daily === null ? "∞" : Math.max(0, info.team.daily - info.team.used), t("team requests left")], [info.models.length, t("Shared models")], [info.keys.length, t("My API keys")]] as [num, label]}
        <div><b>{num}</b><span>{label}</span></div>
      {/each}
    </div>
    <Quotas team={info.team} models={info.models} keys={info.keys} />
    <Connect models={info.models.map((m) => m.name)} keys={info.keys.length} />
    <section id="chat" class="box padded">
      <h2>{t("Test chat")}</h2>
      <Chat key="" />
    </section>
    <Offers {info} {token} {save} />
    <section id="security">
      <h2>{t("Settings")}</h2>
      {@render security()}
    </section>
  </div>
</main>
