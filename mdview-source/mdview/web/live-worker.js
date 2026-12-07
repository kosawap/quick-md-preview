// One event stream for all regular windows in this browser profile.
const ports=new Set();
let stream=null,pickerState=null,sessionToken=null;

self.onconnect=({ports:[port]})=>{
  port.onmessage=({data})=>{
    if(data.close){
      ports.delete(port);
      port.close();
      if(!ports.size){
        stream?.close();
        stream=null;
        pickerState=null;
        sessionToken=null;
      }
      return;
    }
    ports.add(port);
    if(stream&&data.token===sessionToken){
      if(pickerState)port.postMessage(pickerState);
      return;
    }
    stream?.close();
    pickerState=null;
    sessionToken=data.token;
    stream=new EventSource('/api/live?'+new URLSearchParams({t:data.token}));
    stream.onmessage=event=>{
      let message;
      try{message=JSON.parse(event.data)}catch(e){return}
      if(message.type==='file-picker')pickerState=message;
      for(const windowPort of ports)windowPort.postMessage(message);
    };
  };
};
