import { createRouter, createWebHistory } from 'vue-router'
import CaseList from './views/CaseList.vue'
import Workbench from './views/Workbench.vue'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', component: CaseList },
    { path: '/case/:id', component: Workbench, props: true },
  ],
})

export default router
