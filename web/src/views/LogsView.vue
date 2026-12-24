<script setup lang="ts">
import RequestLogsPanel from '../components/RequestLogsPanel.vue'
</script>

<template>
  <div class="logs-view">
    <div class="view-head">
      <div class="view-head-main">
        <div class="view-eyebrow">Observability</div>
        <h1 class="view-title">Logs</h1>
        <p class="view-sub">Request history across your gateway channels, models and API keys.</p>
      </div>
    </div>
    <div class="logs-body">
      <RequestLogsPanel fill />
    </div>
  </div>
</template>

<style scoped>
.logs-view {
  display: flex;
  flex-direction: column;
  gap: 10px;
  height: calc(100vh - 78px);
  min-height: 540px;
}
.logs-body {
  flex: 1 1 auto;
  min-height: 0;
}
@media (max-width: 900px) {
  .logs-view {
    height: auto;
    min-height: 0;
  }
  .logs-body {
    height: 68vh;
    flex: 0 0 auto;
  }
}
</style>
