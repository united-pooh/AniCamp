import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { MotionConfig } from 'framer-motion'
import App from './App'
import '@fontsource/barlow-condensed/latin-500.css'
import '@fontsource/barlow-condensed/latin-600.css'
import '@chinese-fonts/dyh/dist/SmileySans-Oblique/result.css'
import './styles/global.css'
import './styles/components.css'
import './styles/shell.css'
import './styles/pages.css'
import './styles/home.css'
import './styles/work.css'
import './styles/library.css'

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <MotionConfig reducedMotion="user">
      <App />
    </MotionConfig>
  </StrictMode>,
)
