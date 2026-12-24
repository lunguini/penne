<script lang="ts">
export const LIMIT = 10
</script>

<script setup lang="ts">
import { ref } from 'vue'
const props = defineProps<{ name: string }>()
const count = ref(0) // TODO reset
</script>

<template>
  <!-- A card -->
  <div :class="{ active: count > 1 }" class="card" @click.prevent="count++; save(count)">
    <MyItem v-for="(item, i) of items" :key="item.id" v-model="item.name" />
    <p v-if="count">{{ props.name + `n ${count}` }}</p>
    <template #default="{ item, size = 2 }">
      {{ item }}
    </template>
    <input
      :value="
        count
          ? 'yes'
          : 'no'
      "
      disabled>
  </div>
</template>

<style lang="scss" scoped>
// Variables first.
$gap: 4px;
.card {
  &:hover { color: #fff; margin: $gap; }
}
</style>

<i18n lang="json">
{ "hello": true }
</i18n>
